package memory

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestProjectSlug(t *testing.T) {
	for in, want := range map[string]string{
		"/Users/lang/x.y": "-Users-lang-x-y",
		"/Users/lang/GolandProjects/github.com/lang315/context-mode": "-Users-lang-GolandProjects-github-com-lang315-context-mode",
		"/tmp/My Project":      "-tmp-My-Project",
		"/Users/lang/x.y_z @+": "-Users-lang-x-y-z---", // every non-alphanumeric becomes "-"
		"/home/léa/app-1":      "-home-l-a-app-1",      // one "-" per non-ASCII character
	} {
		if got := ProjectSlug(in); got != want {
			t.Errorf("ProjectSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// memoryFixture returns a project dir and Claude config dir (what
// $CLAUDE_CONFIG_DIR names, else ~/.claude) with the three candidate kinds.
func memoryFixture(t *testing.T) (project, claudeDir, memDir string) {
	root := t.TempDir()
	project = filepath.Join(root, "work", "my.app")
	claudeDir = filepath.Join(root, "claude-config")
	memDir = filepath.Join(claudeDir, "projects", ProjectSlug(project), "memory")
	writeFile(t, filepath.Join(project, "CLAUDE.md"), "Project rules: run the widget tests.")
	writeFile(t, filepath.Join(claudeDir, "CLAUDE.md"), "User rules: prefer widget names.")
	writeFile(t, filepath.Join(memDir, "b.md"), "Widget note B.")
	writeFile(t, filepath.Join(memDir, "a.md"), "Widget note A.")
	writeFile(t, filepath.Join(memDir, "c.txt"), "widget ignored: not markdown")
	// Another project's memory dir is never read.
	writeFile(t, filepath.Join(claudeDir, "projects", "-other", "memory", "x.md"), "widget elsewhere")
	return project, claudeDir, memDir
}

func TestAutoMemoryFiles(t *testing.T) {
	project, claudeDir, memDir := memoryFixture(t)
	mtime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(memDir, "a.md"), mtime, mtime); err != nil {
		t.Fatal(err)
	}
	files := AutoMemoryFiles(project, claudeDir)
	var labels []string
	for _, f := range files {
		labels = append(labels, f.Label)
	}
	if got := strings.Join(labels, ","); got != "project/CLAUDE.md,user/CLAUDE.md,memory/a.md,memory/b.md" {
		t.Fatalf("labels = %s", got)
	}
	if files[2].Text != "Widget note A." || !files[2].Mod.Equal(mtime) {
		t.Fatalf("a.md = %+v", files[2])
	}
	if got := AutoMemoryFiles(claudeDir, claudeDir); len(got) != 1 || got[0].Label != "project/CLAUDE.md" {
		t.Fatalf("project = config dir: %+v", got)
	}
}

// filesPromptly runs AutoMemoryFiles and returns its labels, failing when it
// takes over a second: a FIFO or an endless file as a memory file must not
// stall the ctx_search timeline.
func filesPromptly(t *testing.T, project, claudeDir string) string {
	t.Helper()
	done := make(chan []MemoryFile, 1)
	go func() { done <- AutoMemoryFiles(project, claudeDir) }()
	select {
	case files := <-done:
		var labels []string
		for _, f := range files {
			labels = append(labels, f.Label)
		}
		return strings.Join(labels, ",")
	case <-time.After(time.Second):
		t.Fatal("AutoMemoryFiles still running after 1s")
		return ""
	}
}

func TestAutoMemoryFilesSkipFIFO(t *testing.T) {
	project, claudeDir, memDir := memoryFixture(t)
	for _, p := range []string{filepath.Join(project, "CLAUDE.md"), filepath.Join(memDir, "a.md")} {
		os.Remove(p)
		if err := syscall.Mkfifo(p, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := filesPromptly(t, project, claudeDir); got != "user/CLAUDE.md,memory/b.md" {
		t.Fatalf("labels = %s", got)
	}
}

func TestAutoMemoryFilesSkipEndlessFile(t *testing.T) {
	project, claudeDir, memDir := memoryFixture(t)
	for _, p := range []string{filepath.Join(project, "CLAUDE.md"), filepath.Join(memDir, "a.md")} {
		os.Remove(p)
		if err := os.Symlink("/dev/zero", p); err != nil {
			t.Fatal(err)
		}
	}
	if got := filesPromptly(t, project, claudeDir); got != "user/CLAUDE.md,memory/b.md" {
		t.Fatalf("labels = %s", got)
	}
}
