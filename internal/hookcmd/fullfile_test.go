package hookcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFullPathOK(t *testing.T) {
	c := t.TempDir()
	got, err := fullPath(c, filepath.Join(c, "projects", "-p", "abc.jsonl"), "abc", "toolu_01X")
	if want := filepath.Join(c, "projects", "-p", "abc", "tool-results", "cmgo-toolu_01X.txt"); err != nil || got != want {
		t.Fatalf("%q, %v; want %q", got, err, want)
	}
}

func TestFullPathRefusals(t *testing.T) {
	c := t.TempDir()
	p := filepath.Join(c, "projects")
	id129 := strings.Repeat("a", 129)
	for _, r := range []struct{ name, transcript, sid, id string }{
		{"subagent transcript", p + "/-p/abc/subagents/agent-1.jsonl", "abc", "tu1"},
		{"not projects", c + "/other/-p/abc.jsonl", "abc", "tu1"},
		{"no slug", p + "/abc.jsonl", "abc", "tu1"},
		{"other base", p + "/-p/xyz.jsonl", "abc", "tu1"},
		{"sid with slash", p + "/-p/a/b.jsonl", "a/b", "tu1"},
		{"empty sid", p + "/-p/.jsonl", "", "tu1"},
		{"sid ..", p + "/-p/...jsonl", "..", "tu1"},
		{"sid .", p + "/-p/..jsonl", ".", "tu1"},
		{"id with slash", p + "/-p/abc.jsonl", "abc", "a/b"},
		{"id ..", p + "/-p/abc.jsonl", "abc", ".."},
		{"id 129 bytes", p + "/-p/abc.jsonl", "abc", id129},
		{"empty id", p + "/-p/abc.jsonl", "abc", ""},
		{"not clean", p + "/-p/../x/abc.jsonl", "abc", "tu1"},
	} {
		got, err := fullPath(c, r.transcript, r.sid, r.id)
		if err == nil {
			t.Errorf("%s: %q, no error", r.name, got)
			continue
		}
		if msg := err.Error(); strings.Contains(msg, c) || (r.id != "" && strings.Contains(msg, r.id)) {
			t.Errorf("%s: error carries a path or id: %q", r.name, msg)
		}
	}
	// A relative CLAUDE_CONFIG_DIR gives a relative transcript_path: refused.
	if got, err := fullPath("rel", "rel/projects/-p/s.jsonl", "s", "tu1"); err == nil || strings.Contains(err.Error(), "rel/") {
		t.Errorf("relative: %q, %v", got, err)
	}
}

// fullFixture makes <c>/projects/-p and returns c and the file path for
// session abc, id tu1.
func fullFixture(t *testing.T) (c, path string) {
	t.Helper()
	c = t.TempDir()
	if err := os.MkdirAll(filepath.Join(c, "projects", "-p"), 0o755); err != nil {
		t.Fatal(err)
	}
	return c, filepath.Join(c, "projects", "-p", "abc", "tool-results", "cmgo-tu1.txt")
}

func modeOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestWriteFull(t *testing.T) {
	_, path := fullFixture(t)
	f, err := writeFull(path, "whole\noutput\n")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, err := os.ReadFile(path); err != nil || string(b) != "whole\noutput\n" {
		t.Fatalf("%q, %v", b, err)
	}
	if m := modeOf(t, path); m != 0o600 {
		t.Errorf("file mode %o", m)
	}
	for _, d := range []string{filepath.Dir(path), filepath.Dir(filepath.Dir(path))} {
		if m := modeOf(t, d); m != 0o700 {
			t.Errorf("%s mode %o", filepath.Base(d), m)
		}
	}
	f.remove()
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("remove left the file")
	}
}

func TestWriteFullExists(t *testing.T) {
	c, path := fullFixture(t)
	f, err := writeFull(path, "first")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	_, err = writeFull(path, "second")
	if err == nil || strings.Contains(err.Error(), c) || strings.Contains(err.Error(), "cmgo-") {
		t.Fatalf("second write: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "first" {
		t.Fatalf("content %q", b)
	}
}

func TestWriteFullLinks(t *testing.T) {
	link := func(t *testing.T, target, at string) {
		t.Helper()
		if err := os.Symlink(target, at); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("sid dir links to a sibling", func(t *testing.T) {
		c, path := fullFixture(t)
		slug := filepath.Join(c, "projects", "-p")
		os.MkdirAll(filepath.Join(slug, "other", "tool-results"), 0o700)
		link(t, "other", filepath.Join(slug, "abc"))
		if _, err := writeFull(path, "x"); err == nil || strings.Contains(err.Error(), c) {
			t.Fatalf("err %v", err)
		}
		if _, err := os.Lstat(filepath.Join(slug, "other", "tool-results", "cmgo-tu1.txt")); err == nil {
			t.Fatal("written through the link")
		}
	})
	t.Run("tool-results links to a sibling", func(t *testing.T) {
		c, path := fullFixture(t)
		slug := filepath.Join(c, "projects", "-p")
		os.MkdirAll(filepath.Join(slug, "other", "tool-results"), 0o700)
		os.MkdirAll(filepath.Join(slug, "abc"), 0o700)
		link(t, "../other/tool-results", filepath.Join(slug, "abc", "tool-results"))
		if _, err := writeFull(path, "x"); err == nil || strings.Contains(err.Error(), c) {
			t.Fatalf("err %v", err)
		}
		if _, err := os.Lstat(filepath.Join(slug, "other", "tool-results", "cmgo-tu1.txt")); err == nil {
			t.Fatal("written through the link")
		}
	})
	t.Run("slug links elsewhere", func(t *testing.T) {
		c := t.TempDir()
		real := t.TempDir()
		os.MkdirAll(filepath.Join(c, "projects"), 0o755)
		link(t, real, filepath.Join(c, "projects", "-p"))
		path := filepath.Join(c, "projects", "-p", "abc", "tool-results", "cmgo-tu1.txt")
		if _, err := writeFull(path, "x"); err == nil || strings.Contains(err.Error(), c) {
			t.Fatalf("err %v", err)
		}
		if _, err := os.Lstat(filepath.Join(real, "abc")); err == nil {
			t.Fatal("dir made through the link")
		}
	})
	t.Run("file is a dangling link", func(t *testing.T) {
		c, path := fullFixture(t)
		os.MkdirAll(filepath.Dir(path), 0o700)
		target := filepath.Join(c, "target.txt")
		link(t, target, path)
		if _, err := writeFull(path, "x"); err == nil || strings.Contains(err.Error(), c) {
			t.Fatalf("err %v", err)
		}
		if _, err := os.Lstat(target); err == nil {
			t.Fatal("written through the link")
		}
		if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatal("link replaced")
		}
	})
}

func TestSweepFullFiles(t *testing.T) {
	c := t.TempDir()
	now := time.Now()
	old, recent := now.Add(-49*time.Hour), now.Add(-time.Hour)
	tr := filepath.Join(c, "projects", "-p", "abc", "tool-results")
	put := func(p string, mt time.Time) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(tr, "cmgo-a.txt"), old)
	put(filepath.Join(tr, "cmgo-b.txt"), recent)
	put(filepath.Join(tr, "bg72epakm.txt"), old)
	if err := os.MkdirAll(filepath.Join(tr, "cmgo-c.txt"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(filepath.Join(tr, "cmgo-c.txt"), old, old)
	outside := t.TempDir()
	target := filepath.Join(outside, "cmgo-d.txt")
	put(target, old)
	if err := os.Symlink(target, filepath.Join(tr, "cmgo-d.txt")); err != nil {
		t.Fatal(err)
	}
	put(filepath.Join(outside, "sid", "tool-results", "cmgo-e.txt"), old)
	if err := os.Symlink(filepath.Join(outside, "sid"), filepath.Join(c, "projects", "-p", "linked")); err != nil {
		t.Fatal(err)
	}
	// A linked <slug> and a linked tool-results are skipped too.
	put(filepath.Join(outside, "slug", "sid", "tool-results", "cmgo-f.txt"), old)
	if err := os.Symlink(filepath.Join(outside, "slug"), filepath.Join(c, "projects", "-linked")); err != nil {
		t.Fatal(err)
	}
	put(filepath.Join(outside, "tr", "cmgo-g.txt"), old)
	if err := os.MkdirAll(filepath.Join(c, "projects", "-p", "abc2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "tr"), filepath.Join(c, "projects", "-p", "abc2", "tool-results")); err != nil {
		t.Fatal(err)
	}

	if n := SweepFullFiles(c, now); n != 1 {
		t.Errorf("removed %d, want 1", n)
	}
	for p, want := range map[string]bool{
		filepath.Join(tr, "cmgo-a.txt"):                                     false,
		filepath.Join(tr, "cmgo-b.txt"):                                     true,
		filepath.Join(tr, "bg72epakm.txt"):                                  true,
		filepath.Join(tr, "cmgo-c.txt"):                                     true,
		filepath.Join(tr, "cmgo-d.txt"):                                     true,
		target:                                                              true,
		filepath.Join(outside, "sid", "tool-results", "cmgo-e.txt"):         true,
		filepath.Join(outside, "slug", "sid", "tool-results", "cmgo-f.txt"): true,
		filepath.Join(outside, "tr", "cmgo-g.txt"):                          true,
	} {
		if _, err := os.Lstat(p); (err == nil) != want {
			t.Errorf("%s exists %v, want %v", filepath.Base(p), err == nil, want)
		}
	}
	if n := SweepFullFiles(filepath.Join(c, "none"), now); n != 0 {
		t.Errorf("missing dir: %d", n)
	}
}
