package mcpserver

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lang315/context-mode-go/internal/security"
	"github.com/lang315/context-mode-go/internal/store"
)

func batchCall(commands, queries []string) string {
	return args("commands", commands, "queries", queries)
}

func TestBatchReplies(t *testing.T) {
	for _, c := range []struct {
		name              string
		commands, queries []string
		want              string
	}{
		// v2 golden b-answer: the unseen block costs less than the footer, so it is printed, marker included.
		{"answer", []string{"echo alpha", "echo beta"}, []string{"alpha"}, "## alpha\nalpha\n$ echo beta\nbeta"},
		// v2 golden b-footer, with cmgo's label (spec §7).
		{"footer", []string{"seq 1 3000"}, []string{"zzz-none"}, "## zzz-none\nNo hits.\nmore: ctx_search({queries:[...], source:\"ctx_batch:1\"})"},
		// v2 merges both blocks into one chunk and shows "$ exit 4" too (golden b-exit); cmgo's blocks are
		// separate spans and the second shows nothing.
		{"exit line", []string{"echo a", "exit 4"}, []string{"a"}, "exit 4\n## a\na"},
		{"earlier exits", []string{"exit 3", "echo a", "exit 4", "exit 5"}, []string{"a"}, "exit 3 (command 1)\nexit 4 (command 3)\nexit 5\n## a\na"},
		{"signal, one not run", []string{"echo a; kill -9 $$", "echo b"}, []string{"a"},
			"Not run: command 2.\nKilled by signal SIGKILL: the process started and the signal ended it. Fix: check what sent SIGKILL (the command itself, a memory limit or a timeout tool); the command and PATH are fine.\n## a\na"},
		{"seen", []string{"echo alpha"}, []string{"alpha", "alpha"}, "## alpha\nalpha\n## alpha\nNo new section."},
		{"empty output", []string{"true", "echo hi"}, []string{"hi"}, "## hi\nhi"},
	} {
		h := newHarness(t, nil)
		got, isErr := h.call("ctx_batch", batchCall(c.commands, c.queries))
		if got != c.want || isErr {
			t.Errorf("%s: got %q (isError %v), want %q", c.name, got, isErr, c.want)
		}
	}
}

func TestBatchStop(t *testing.T) {
	old := batchDeadline
	batchDeadline = 200 * time.Millisecond
	t.Cleanup(func() { batchDeadline = old })
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_batch", batchCall([]string{"sleep 5", "touch m", "true"}, []string{"x"}))
	if !strings.HasPrefix(got, "Not run: commands 2 to 3.\nTimed out after 200 ms. Fix: pass background: true.\n## x\n") || isErr {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
	if _, err := os.Stat(filepath.Join(h.Project, "m")); err == nil {
		t.Fatal("the command after the timeout ran")
	}
}

func TestBatchSerial(t *testing.T) {
	h := newHarness(t, nil)
	for _, want := range []string{"ctx_batch:1", "ctx_batch:2"} {
		h.call("ctx_batch", batchCall([]string{"echo x"}, []string{"x"}))
		if src, err := h.Deps.Store.SourceByLabel(h.Deps.Cfg.ProjectKey, want); err != nil || src == nil {
			t.Fatalf("%s not indexed: %v", want, err)
		}
	}
	if got := h.sourceText("ctx_batch:1"); got != "$ echo x\nx\n" {
		t.Fatalf("stored text %q", got)
	}
}

func TestBatchDenied(t *testing.T) {
	h := newHarness(t, nil)
	h.writeSettings("Bash(sudo *)")
	got, isErr := h.call("ctx_batch", batchCall([]string{"touch m", "sudo ls"}, []string{"x"}))
	if got != security.BlockedMessage("Bash(sudo *)") || !isErr {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
	if _, err := os.Stat(filepath.Join(h.Project, "m")); err == nil {
		t.Fatal("a command ran before the deny check")
	}
}

func TestBatchLongQuery(t *testing.T) {
	h := newHarness(t, nil)
	got, _ := h.call("ctx_batch", batchCall([]string{"echo a"}, []string{strings.Repeat("q", 300)}))
	if !strings.HasPrefix(got, "## query 1\n") {
		t.Fatalf("got %q", got)
	}
}

func TestBatchFallsBackToProject(t *testing.T) {
	h := newHarness(t, nil)
	h.index("notes", store.Chunk{Title: "Notes", Content: "the walrus sleeps on ice"})
	got, _ := h.call("ctx_batch", batchCall([]string{"echo nothing here"}, []string{"walrus"}))
	if !strings.HasPrefix(got, "## walrus\n") || !strings.Contains(got, "walrus") || strings.Contains(got, "No hits.") {
		t.Fatalf("got %q", got)
	}
}

func TestBatchFallbackSession(t *testing.T) {
	h := searchHarness(t)
	k := h.Deps.key()
	h.index("mine", store.Chunk{Title: "Mine", Content: "the walrus of s1"})
	k.Session = "s2"
	if _, err := h.Deps.Store.Index(k, "theirs", []store.Chunk{{Title: "Theirs", Content: "the walrus of s2"}}); err != nil {
		t.Fatal(err)
	}
	got, _ := h.call("ctx_batch", batchCall([]string{"echo nothing here"}, []string{"walrus"}))
	if !strings.Contains(got, "walrus of s1") || strings.Contains(got, "walrus of s2") {
		t.Fatalf("session s1: %q", got)
	}
	h.Deps.Session = func() string { return "" } // unknown session: worktree scope
	got, _ = h.call("ctx_batch", batchCall([]string{"echo nothing here"}, []string{"walrus"}))
	if !strings.Contains(got, "walrus of s") {
		t.Fatalf("no session: %q", got)
	}
}

func TestWritersSetKey(t *testing.T) {
	site := newFetchSite(t)
	h := searchHarness(t)
	h.call("ctx_execute", args("language", "shell", "code", "seq 1 5", "intent", "three"))
	h.call("ctx_batch", batchCall([]string{"echo a"}, []string{"a"}))
	h.call("ctx_index", indexCall(site.URL+"/page"))
	db, err := sql.Open("sqlite3", (&url.URL{Scheme: "file", Path: h.Deps.Cfg.DBPath}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT label, worktree, session_id FROM sources")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var label, worktree, session string
		if err := rows.Scan(&label, &worktree, &session); err != nil {
			t.Fatal(err)
		}
		if worktree != h.Deps.Cfg.Worktree || session != "s1" {
			t.Errorf("%s: worktree %q session %q", label, worktree, session)
		}
		n++
	}
	if n != 3 {
		t.Fatalf("%d sources, want 3", n)
	}
}

func TestBatchStrict(t *testing.T) {
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_batch", `{"commands":[],"queries":["a"]}`)
	want := `ctx_batch: commands: Too small: expected array to have >=1 items. Correct call: ctx_batch({commands:["git log --oneline -5"],queries:["recent changes"]})`
	if got != want || !isErr {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
}

// Five queries each show their own chunk of the batch output: with 4096 B
// chunks a query's share (about 3,200 B) is under one chunk and every
// section is "No new section.".
func TestBatchFiveQueriesShowOwnOutput(t *testing.T) {
	h := newHarness(t, nil)
	words := []string{"alpha", "bravo", "charlie", "delta", "foxtrot"}
	code := `for w in alpha bravo charlie delta foxtrot; do seq -f "filler-%05g" 1 150; echo "marker-$w-line"; done`
	got, isErr := h.call("ctx_batch", batchCall([]string{code}, words))
	t.Logf("reply (%d B):\n%s", len(got), firstLines(got, 20))
	if isErr {
		t.Fatalf("isError: %s", got)
	}
	secs := strings.Split(got, "## ")[1:]
	if len(secs) != 5 {
		t.Fatalf("%d sections:\n%s", len(secs), got)
	}
	for i, w := range words {
		if strings.Contains(secs[i], "No new section.") || !strings.Contains(secs[i], "\nmarker-"+w+"-line") {
			t.Errorf("section %q lacks its own output:\n%s", w, secs[i])
		}
	}
}

func TestBatchKeepsLongLine(t *testing.T) {
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_batch", batchCall([]string{`printf 'needle %.0s' $(seq 1 428); echo`}, []string{"needle"}))
	if isErr || !strings.Contains(got, "## needle\n"+longLine+"\n") && !strings.HasSuffix(got, "## needle\n"+longLine) {
		t.Fatalf("the long line is not intact (isError %v):\n%.300s", isErr, got)
	}
}

// A head over the chunk size is split across chunks; none of it is shown.
func TestBatchLongHeadHidden(t *testing.T) {
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_batch", batchCall([]string{"echo needlexyz # " + strings.Repeat("c", 1500)}, []string{"needlexyz"}))
	if isErr || got != "## needlexyz\nneedlexyz" {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
}

// A block whose output has no trailing newline does not run into the next
// block: only a chunk cut inside a block's line glues to its successor.
func TestBatchBlocksStaySeparate(t *testing.T) {
	// Both queries miss, so the unseen raw text is appended.
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_batch", batchCall([]string{"printf abc", "echo def"}, []string{"zzz-none"}))
	if isErr || !strings.Contains(got, "\nabc\n") && !strings.HasSuffix(got, "\nabc") || strings.Contains(got, "abcdef") {
		t.Fatalf("unseen: got %q (isError %v)", got, isErr)
	}
	// One query matches both blocks' chunks: they share a section.
	h = newHarness(t, nil)
	got, isErr = h.call("ctx_batch", batchCall([]string{"printf 'wordx abc'", "echo wordx def"}, []string{"wordx"}))
	if isErr || strings.Contains(got, "abcdef") || strings.Contains(got, "abcwordx") || !strings.Contains(got, "wordx abc\n") && !strings.Contains(got, "\nwordx abc") {
		t.Fatalf("section: got %q (isError %v)", got, isErr)
	}
}
