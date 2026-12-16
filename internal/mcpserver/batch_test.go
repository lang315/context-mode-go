package mcpserver

import (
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
	got, isErr := h.call("ctx_batch", batchCall([]string{"sleep 5", "touch m"}, []string{"x"}))
	if first, _, _ := strings.Cut(got, "\n"); first != "Timed out after 200 ms. Fix: pass background: true." || isErr {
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

func TestBatchStrict(t *testing.T) {
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_batch", `{"commands":[],"queries":["a"]}`)
	want := `ctx_batch: commands: Too small: expected array to have >=1 items. Correct call: ctx_batch({commands:["git log --oneline -5"],queries:["recent changes"]})`
	if got != want || !isErr {
		t.Fatalf("got %q (isError %v)", got, isErr)
	}
}
