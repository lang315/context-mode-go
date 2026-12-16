package walk

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

func put(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
}

// tree makes a temp walk root, as a realpath.
func tree(t *testing.T) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func rels(fs []File) []string {
	out := []string{}
	for _, f := range fs {
		out = append(out, f.Rel)
	}
	return out
}

// dirWithin runs Dir with a deadline, so a walk that blocks fails the test.
func dirWithin(t *testing.T, root, contain string) []File {
	t.Helper()
	done := make(chan []File, 1)
	go func() { done <- Dir(root, contain) }()
	select {
	case fs := <-done:
		return fs
	case <-time.After(5 * time.Second):
		t.Fatal("walk blocked")
		return nil
	}
}

func check(t *testing.T, got []File, want ...string) {
	t.Helper()
	if !slices.Equal(rels(got), want) {
		t.Errorf("walk %q, want %q", rels(got), want)
	}
}

func TestWalkNestedGitignore(t *testing.T) {
	r := tree(t)
	put(t, r, ".gitignore", "*.log\nbuild/**\n!build/keep.txt\ncache/\n")
	put(t, r, "a.txt", "a")
	put(t, r, "x.log", "x")
	put(t, r, "build/keep.txt", "k")
	put(t, r, "build/drop.txt", "d")
	put(t, r, "cache/c.txt", "c")
	put(t, r, "sub/.gitignore", "!x.log\n/only.txt\n")
	put(t, r, "sub/x.log", "s")
	put(t, r, "sub/only.txt", "o")
	put(t, r, "sub/deep/only.txt", "o")
	put(t, r, "only.txt", "o")
	check(t, dirWithin(t, r, r), ".gitignore", "a.txt", "only.txt", "build/keep.txt", "sub/.gitignore", "sub/x.log", "sub/deep/only.txt")
	if fs := Dir(r, r); fs[1].Abs != filepath.Join(r, "a.txt") {
		t.Errorf("Abs %q", fs[1].Abs)
	}
}

func TestWalkSkips(t *testing.T) {
	r := tree(t)
	put(t, r, ".git/HEAD", "h")
	put(t, r, "sub/.git", "gitdir: x")
	put(t, r, "a.txt", "a")
	put(t, r, ".gitignore", "ign/\n")
	put(t, r, "ign/x.txt", "x")
	put(t, r, "locked/x.txt", "x")
	if err := os.Chmod(filepath.Join(r, "locked"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(r, "locked"), 0o755) })
	check(t, dirWithin(t, r, r), ".gitignore", "a.txt")
}

func TestWalkLinks(t *testing.T) {
	r := tree(t)
	out := tree(t)
	put(t, out, "secret.txt", "s")
	put(t, r, "real/f.txt", "f")
	link(t, filepath.Join(r, "missing"), filepath.Join(r, "dangling"))
	link(t, filepath.Join(out, "secret.txt"), filepath.Join(r, "out.txt"))
	link(t, out, filepath.Join(r, "outdir"))
	link(t, "..", filepath.Join(r, "real", "loop"))
	link(t, filepath.Join(r, "real", "f.txt"), filepath.Join(r, "in.txt"))
	check(t, dirWithin(t, r, r), "in.txt", "real/f.txt")
	// The walk of a subfolder follows a link inside contain, even outside the subfolder.
	r2 := tree(t)
	put(t, r2, "w/x.txt", "x")
	put(t, r2, "other/f.txt", "f")
	link(t, filepath.Join(r2, "other"), filepath.Join(r2, "w", "lr"))
	check(t, dirWithin(t, filepath.Join(r2, "w"), r2), "x.txt", "lr/f.txt")
	check(t, dirWithin(t, filepath.Join(r2, "w"), filepath.Join(r2, "w")), "x.txt")
}

func TestWalkSkipsNonRegular(t *testing.T) {
	r := tree(t)
	put(t, r, "a.txt", "a")
	if err := syscall.Mkfifo(filepath.Join(r, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(r, "sub", ".gitignore"), 0o644); err == nil {
		t.Fatal("expected no sub dir yet")
	}
	put(t, r, "sub/b.txt", "b")
	if err := syscall.Mkfifo(filepath.Join(r, "sub", ".gitignore"), 0o644); err != nil {
		t.Fatal(err)
	}
	link(t, filepath.Join(r, "fifo"), filepath.Join(r, "fifolink"))
	check(t, dirWithin(t, r, r), "a.txt", "sub/b.txt")
}

func TestWalkOrder(t *testing.T) {
	r := tree(t)
	for _, f := range []string{"z.txt", "a/b.txt", "a/c/d.txt", "b/a.txt", "a/C.txt", "a/c/a.txt", "a.b/x.txt", "\U0001F600.txt", "\uFF5E.txt"} {
		put(t, r, f, "x")
	}
	// JS order: "." (0x2E) < "C" < "b"; U+FF5E is one code unit above the
	// surrogate pair of U+1F600 (0xD83D...), so it sorts after it.
	check(t, dirWithin(t, r, r), "z.txt", "\U0001F600.txt", "\uFF5E.txt", "a/C.txt", "a/b.txt", "a/c/a.txt", "a/c/d.txt", "a.b/x.txt", "b/a.txt")
}
