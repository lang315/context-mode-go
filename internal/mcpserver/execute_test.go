package mcpserver

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/security"
	"github.com/lang315/context-mode-go/internal/store"
)

// writeProjectFile writes body to <project>/name.
func (h *harness) writeProjectFile(name, body string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(h.Project, name)), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.Project, name), []byte(body), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func TestExecuteReplies(t *testing.T) {
	h := newHarness(t, nil)
	for _, c := range []struct {
		name, args, want string
		isErr            bool
	}{
		{"bare", args("language", "shell", "code", "echo hi"), "hi\n", false},
		{"empty", args("language", "shell", "code", "true"), "exit 0 · 0 B\n", false},
		{"fail", args("language", "shell", "code", "echo out; echo err >&2; exit 3"), "exit 3 · 8 B\nout\nerr\n", true},
		{"soft exit", args("language", "shell", "code", "exit 1"), "exit 1 · 0 B\n", false},
		{"summary", args("language", "shell", "code", "echo hi", "summary", true), "exit 0 · 3 B\n```shell\necho hi\n```\nhi\n", false},
		{"timeout", args("language", "shell", "code", "sleep 5", "timeoutMs", 200), "Timed out after 200 ms. Fix: pass background: true.", true},
		{"held", args("language", "shell", "code", "(sleep 5 &); echo hi"),
			"hi\n\nnote: the command ended while a background process still held its output; that process was stopped, so output it would write later does not exist.\n", false},
		{"signal", args("language", "shell", "code", "echo partial; kill -9 $$"), "Killed by signal SIGKILL: the process started and the signal ended it. Fix: check what sent SIGKILL (the command itself, a memory limit or a timeout tool); the command and PATH are fine.\npartial\n", true},
		{"strict", `{"language":"shell","code":"x","cwd":"/"}`,
			`ctx_execute: Unknown field "cwd". Fix: use "queries". Correct call: ctx_execute({language:"shell",code:"git log --oneline -5"})`, true},
	} {
		got, isErr := h.call("ctx_execute", c.args)
		if got != c.want || isErr != c.isErr {
			t.Errorf("%s: got %q (isError %v), want %q (%v)", c.name, got, isErr, c.want, c.isErr)
		}
	}
}

func TestExecuteBackground(t *testing.T) {
	h := newHarness(t, nil)
	start := time.Now()
	got, isErr := h.call("ctx_execute", args("language", "shell", "code", "sleep 30", "background", true))
	h.Deps.Exec.Shutdown()
	if !regexp.MustCompile(`^started in background, pid [0-9]+$`).MatchString(got) || isErr {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}

// A background run ends, children included, at the timeoutMs the caller gave.
func TestExecuteBackgroundTimeout(t *testing.T) {
	h := newHarness(t, nil)
	got, _ := h.call("ctx_execute", args("language", "shell", "code", "sleep 30 & sleep 30", "background", true, "timeoutMs", 300))
	t.Cleanup(h.Deps.Exec.Shutdown)
	pid, err := strconv.Atoi(strings.TrimPrefix(got, "started in background, pid "))
	if err != nil {
		t.Fatalf("got %q", got)
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(-pid, 0) != syscall.ESRCH; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("group %d still running 5 s after a 300 ms timeoutMs", pid)
		}
	}
}

func TestExecuteNoRuntime(t *testing.T) {
	t.Setenv("PATH", "")
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_execute", args("language", "csharp", "code", "x"))
	if got != "No csharp runtime on PATH. Fix: install it or pick another language." || !isErr {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
}

func TestExecuteFile(t *testing.T) {
	h := newHarness(t, nil)
	h.writeProjectFile("a.txt", "file body\n")
	got, isErr := h.call("ctx_execute", args("language", "shell", "file", "a.txt", "code", `cat "$CTX_FILE"; echo "${FILE_CONTENT-unset}"`))
	if got != "file body\nunset\n" || isErr {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
}

func TestExecuteFileOutside(t *testing.T) {
	h := newHarness(t, nil)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(h.Project, "link")); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"../x", "link/x", "/etc/hosts"} {
		got, isErr := h.call("ctx_execute", args("language", "shell", "file", file, "code", "touch marker"))
		if got != outsideRootLine(file, h.Project) || !isErr {
			t.Errorf("%s: got %q (isError %v)", file, got, isErr)
		}
	}
	if _, err := os.Stat(filepath.Join(h.Project, "marker")); err == nil {
		t.Fatal("code ran for a refused file")
	}
}

func TestExecuteFileDenied(t *testing.T) {
	h := newHarness(t, nil)
	h.writeSettings("Read(.env)")
	got, isErr := h.call("ctx_execute", args("language", "shell", "file", "sub/.env", "code", "touch marker"))
	if got != "File access blocked by security policy: path matches Read deny pattern .env" || !isErr {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
	if _, err := os.Stat(filepath.Join(h.Project, "marker")); err == nil {
		t.Fatal("code ran for a denied file")
	}
}

func TestExecuteCodeDenied(t *testing.T) {
	h := newHarness(t, nil)
	h.writeSettings("Bash(sudo *)")
	got, isErr := h.call("ctx_execute", args("language", "shell", "code", "touch m; sudo ls"))
	if got != security.BlockedMessage("Bash(sudo *)") || !isErr {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
	if _, err := os.Stat(filepath.Join(h.Project, "m")); err == nil {
		t.Fatal("denied code ran")
	}
}

// sourceText joins the stored chunks of a label.
func (h *harness) sourceText(label string) string {
	h.t.Helper()
	src, err := h.Deps.Store.SourceByLabel(h.Deps.Cfg.ProjectKey, label)
	if err != nil || src == nil {
		h.t.Fatalf("source %q: %v %v", label, src, err)
	}
	cs, err := h.Deps.Store.SourceChunks(src.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	var b strings.Builder
	for _, c := range cs {
		b.WriteString(c.Content)
	}
	return b.String()
}

func TestExecuteLarge(t *testing.T) {
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_execute", args("language", "shell", "code", "seq 1 20000"))
	if isErr || !strings.HasPrefix(got, "exit 0 · 108894 B\n") || !strings.Contains(got, "\n19999\n20000\nctx_search(") || !strings.HasSuffix(got, "\n"+`ctx_search({queries:[""], source:"ctx_execute:seq 1 20000"})`) {
		t.Fatalf("reply:\n%.200s\n...\n%s", got, got[max(0, len(got)-200):])
	}
	if len(got) > 4096 {
		t.Fatalf("reply is %d bytes", len(got))
	}
	// No intent: every score ties, so the later chunks win (v2 select).
	if !strings.Contains(got, "\n20000\n") {
		t.Errorf("tail not shown:\n%s", got[max(0, len(got)-300):])
	}
	if text := h.sourceText("ctx_execute:seq 1 20000"); len(text) != 108894 || !strings.HasPrefix(text, "1\n2\n") || !strings.HasSuffix(text, "19999\n20000\n") {
		t.Fatalf("stored text: %d bytes", len(text))
	}
}

// A needle in the small last chunk shows in the preview. (Output is chunked at
// 1024 B since PR 6a, so full chunks fit the preview too.)
func TestExecuteIntent(t *testing.T) {
	h := newHarness(t, nil)
	// 22-byte lines: five 4092-byte chunks, then a small last chunk with the needle.
	code := `yes filler-line-of-text | head -n 1000; echo needle-xyz; echo tail`
	got, isErr := h.call("ctx_execute", args("language", "shell", "code", code, "intent", "needle-xyz"))
	label := execLabel(code)
	if isErr || !strings.Contains(got, "needle-xyz\n") || !strings.HasSuffix(got, `ctx_search({queries:["needle-xyz"], source:`+string(hookio.QuoteString(label))+`})`) {
		t.Fatalf("reply:\n%s", got)
	}
}

func TestExecuteLongIntent(t *testing.T) {
	h := newHarness(t, nil)
	got, _ := h.call("ctx_execute", args("language", "shell", "code", "seq 1 20000", "intent", strings.Repeat("q", 300)))
	if !strings.HasSuffix(got, `ctx_search({queries:[...], source:"ctx_execute:seq 1 20000"})`) {
		t.Fatalf("reply ends %q", got[max(0, len(got)-120):])
	}
}

func TestExecuteFitEdge(t *testing.T) {
	h := newHarness(t, nil)
	got, _ := h.call("ctx_execute", args("language", "shell", "code", `head -c 16379 /dev/zero | tr '\0' a; echo`))
	if !strings.HasPrefix(got, "exit 0 · 16380 B\n") || !strings.Contains(got, "\nctx_search({queries:[") {
		t.Fatalf("reply:\n%.100s ... %s", got, got[max(0, len(got)-120):])
	}
}

func TestExecuteCapMultibyte(t *testing.T) {
	h := newHarness(t, nil)
	got, _ := h.call("ctx_execute", args("language", "shell", "code", `printf 'é%.0s' $(seq 1 9000)`, "intent", ""))
	if !utf8.ValidString(got) || len(got) > outputCap || !strings.HasPrefix(got, "exit 0 · 18000 B\n") {
		t.Fatalf("valid %v, %d bytes: %.60q", utf8.ValidString(got), len(got), got)
	}
}

func TestExecLabel(t *testing.T) {
	if got := execLabel("echo hi\nmore"); got != "ctx_execute:echo hi" {
		t.Errorf("got %q", got)
	}
	if got := execLabel(strings.Repeat("é", 100)); utf8.RuneCountInString(got) != 80 {
		t.Errorf("got %d code points", utf8.RuneCountInString(got))
	}
}

func TestPickChunks(t *testing.T) {
	cs := []store.StoredChunk{{ID: 1, Content: "aaaa\n"}, {ID: 2, Content: "bb\n"}, {ID: 3, Content: "cccccc"}}
	// Scores: 2 best, then 1; 3 has none. Budget 8: "bb" (2) + 1 + "aaaa" (4) = 7, "cccccc" skipped.
	text, skipped := pickChunks(cs, map[int64]float64{1: 1, 2: 5}, 8)
	if text != "aaaa\nbb" || !skipped {
		t.Errorf("got %q, %v", text, skipped)
	}
	// Ties: the later chunk first.
	if text, skipped := pickChunks(cs, nil, 9); text != "bb\ncccccc" || !skipped {
		t.Errorf("ties: got %q, %v", text, skipped)
	}
	// One trailing newline per chunk is dropped before the join: contiguous
	// spans join back to the original text, and the cost is the joined bytes.
	lines := []store.StoredChunk{{ID: 1, Content: "a\nb\n"}, {ID: 2, Content: "c\n"}}
	if text, skipped := pickChunks(lines, nil, 5); text != "a\nb\nc" || skipped {
		t.Errorf("lines: got %q, %v", text, skipped)
	}
	if text, skipped := pickChunks(cs, nil, 9); text != "bb\ncccccc" || !skipped {
		t.Errorf("ties: got %q, %v", text, skipped)
	}
	if text, skipped := pickChunks(cs, nil, 100); text != "aaaa\nbb\ncccccc" || skipped {
		t.Errorf("all: got %q, %v", text, skipped)
	}
}

// A 50 KB output with an intent previews whole 1024 B chunks that match it:
// with 4096 B chunks every chunk is over the preview budget and none shows.
func TestExecutePreviewShowsChunks(t *testing.T) {
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_execute", args("language", "shell", "code", `seq -f "row%06g" 1 5000`, "intent", "row000500 row002500 row004500"))
	t.Logf("reply (%d B):\n%s", len(got), firstLines(got, 20))
	if isErr || !strings.HasPrefix(got, "exit 0 · 50000 B\n") {
		t.Fatalf("head: %.80q (isError %v)", got, isErr)
	}
	for _, line := range []string{"row000500", "row002500", "row004500"} {
		if !strings.Contains(got, "\n"+line+"\n") {
			t.Errorf("%s not in the preview", line)
		}
	}
	if !strings.HasSuffix(got, "})") || !strings.Contains(got, "\nctx_search({queries:[") {
		t.Errorf("reply does not end with the more line: %q", got[max(0, len(got)-120):])
	}
	if len(got) > 4096 {
		t.Errorf("reply is %d bytes", len(got))
	}
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// longLine is a 2,996 B line of "needle " words: ChunkSpans cuts it into three
// pieces, and the cut ones do not end in "\n".
var longLine = strings.Repeat("needle ", 428)

// A line longer than a chunk comes back whole: the pieces of a cut line join
// with no separator.
func TestPickChunksJoinsCutLine(t *testing.T) {
	cs := []store.StoredChunk{{ID: 1, Content: "head\nabc"}, {ID: 2, Content: "def"}, {ID: 3, Content: "ghi\n"}, {ID: 4, Content: "next\n"}}
	text, skipped := pickChunks(cs, nil, 100)
	if text != "head\nabcdefghi\nnext" || skipped {
		t.Errorf("got %q, %v", text, skipped)
	}
	// Not adjacent: a skipped chunk between two picked ones keeps the "\n".
	text, _ = pickChunks(cs, map[int64]float64{1: 2, 3: 1}, 12)
	if text != "head\nabc\nghi" {
		t.Errorf("gap: got %q", text)
	}
}

func TestExecutePreviewKeepsLongLine(t *testing.T) {
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_execute", args("language", "shell", "code", `printf 'needle %.0s' $(seq 1 428); echo`, "intent", "needle"))
	if isErr || got != "exit 0 · 2997 B\n"+longLine {
		t.Fatalf("the long line is not intact (isError %v):\n%.300s", isErr, got)
	}
}

// An un-anchored Read deny covers every root a call may read, not only the
// project; an anchored one stays where it points.
func TestReadDenyInAddedDirectory(t *testing.T) {
	extra := t.TempDir()
	os.MkdirAll(filepath.Join(extra, "conf"), 0o755)
	os.WriteFile(filepath.Join(extra, "conf", ".env"), []byte("SECRET=zebrafish"), 0o644)
	os.WriteFile(filepath.Join(extra, "conf", "ok.txt"), []byte("plain heron"), 0o644)
	h, _ := newHarnessWith(t, nil, extra)
	h.writeSettings("Read(.env)", "Read(/conf/ok.txt)")
	for _, c := range []struct{ tool, args string }{
		{"ctx_index", args("path", filepath.Join(extra, "conf", ".env"))},
		{"ctx_execute", args("language", "shell", "code", `cat "$CTX_FILE"`, "file", filepath.Join(extra, "conf", ".env"))},
	} {
		if out, isErr := h.call(c.tool, c.args); !isErr || !strings.Contains(out, "Read deny pattern .env") {
			t.Errorf("%s: %q, want the Read deny", c.tool, out)
		}
	}
	if out, isErr := h.call("ctx_index", args("path", filepath.Join(extra, "conf"))); isErr {
		t.Errorf("folder walk: %q", out)
	}
	if out, _ := h.call("ctx_search", `{"queries":["heron"]}`); !strings.Contains(out, "plain heron") {
		t.Errorf("a rule anchored at the project hid a file of another root: %q", out)
	}
	if out, _ := h.call("ctx_search", `{"queries":["zebrafish"]}`); strings.Contains(out, "SECRET=") {
		t.Errorf("walk indexed the denied file: %q", out)
	}
}
