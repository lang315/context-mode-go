package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// linkedRepo builds a main repo m and linked worktrees from files only, as
// git worktree add lays them out, and returns the realpath of root.
func linkedRepo(t *testing.T, names ...string) string {
	t.Helper()
	root := real(t, t.TempDir())
	put(t, root, "m/.git/HEAD", testHead)
	for _, n := range names {
		addWorktree(t, root, n, filepath.Join(root, n, ".git"))
		put(t, root, n+"/.git", "gitdir: "+filepath.Join(root, "m/.git/worktrees", n)+"\n")
	}
	return root
}

// addWorktree writes the entry m/.git/worktrees/<n> whose gitdir file names dotGit.
func addWorktree(t *testing.T, root, n, dotGit string) {
	t.Helper()
	e := "m/.git/worktrees/" + n + "/"
	put(t, root, e+"gitdir", dotGit+"\n")
	put(t, root, e+"commondir", "../..\n")
	put(t, root, e+"HEAD", testHead)
}

func TestLoadWorktreeDir(t *testing.T) {
	tmp := t.TempDir()
	put(t, tmp, "Proj/.git/HEAD", testHead)
	mkdir(t, tmp, "Proj/sub")
	load := func(project string) Config {
		t.Helper()
		c, err := Load(env(map[string]string{"HOME": "/h", "CMGO_PROJECT_DIR": project}), nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if got := load(filepath.Join(tmp, "Proj/sub")).WorktreeDir; got != filepath.Join(tmp, "Proj") {
		t.Errorf("WorktreeDir %q, want %q", got, filepath.Join(tmp, "Proj"))
	}
	if runtime.GOOS == "darwin" {
		if got := load(filepath.Join(tmp, "PROJ/sub")).WorktreeDir; got != filepath.Join(tmp, "PROJ") {
			t.Errorf("case: WorktreeDir %q, want %q", got, filepath.Join(tmp, "PROJ"))
		}
	}
	if err := os.Symlink(filepath.Join(tmp, "Proj"), filepath.Join(tmp, "ln")); err != nil {
		t.Fatal(err)
	}
	if got := load(filepath.Join(tmp, "ln/sub")).WorktreeDir; got != filepath.Join(tmp, "ln") {
		t.Errorf("link: WorktreeDir %q, want %q", got, filepath.Join(tmp, "ln"))
	}
	plain := mkdir(t, tmp, "plain/x")
	if got := load(plain).WorktreeDir; got != plain {
		t.Errorf("no repo: WorktreeDir %q, want %q", got, plain)
	}
}

func TestLoadClaudeTmpDir(t *testing.T) {
	wd := func() (string, error) { return "/work/p", nil }
	c, err := Load(env(map[string]string{"HOME": "/h"}), wd)
	if err != nil || c.ClaudeTmpDir != "/tmp" {
		t.Fatalf("unset: %q, %v", c.ClaudeTmpDir, err)
	}
	c, err = Load(env(map[string]string{"HOME": "/h", "CLAUDE_CODE_TMPDIR": "/x"}), wd)
	if err != nil || c.ClaudeTmpDir != "/x" {
		t.Fatalf("set: %q, %v", c.ClaudeTmpDir, err)
	}
}

func TestRepoWorktrees(t *testing.T) {
	root := linkedRepo(t, "w2", "w1")
	want := []string{filepath.Join(root, "m"), filepath.Join(root, "w1"), filepath.Join(root, "w2")}
	for _, from := range []string{"w1", "m", "w2"} {
		if got := RepoWorktrees(filepath.Join(root, from)); !slices.Equal(got, want) {
			t.Errorf("from %s: %q, want %q", from, got, want)
		}
	}
	if got := RepoWorktrees(mkdir(t, t.TempDir(), "plain")); got != nil {
		t.Errorf("outside a repo: %q", got)
	}
}

func TestRepoWorktreesBackPointer(t *testing.T) {
	root := linkedRepo(t, "w1")
	// evil1's .git points at another entry; evil2 has no .git at all.
	addWorktree(t, root, "evil1", filepath.Join(root, "evil1/.git"))
	put(t, root, "evil1/.git", "gitdir: "+filepath.Join(root, "m/.git/worktrees/w1")+"\n")
	addWorktree(t, root, "evil2", filepath.Join(root, "evil2/.git"))
	mkdir(t, root, "evil2")
	want := []string{filepath.Join(root, "m"), filepath.Join(root, "w1")}
	if got := RepoWorktrees(filepath.Join(root, "w1")); !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestRepoWorktreesGuard(t *testing.T) {
	root := linkedRepo(t, "w1")
	fifo := filepath.Join(root, "m/.git/worktrees/fifo")
	mkdir(t, fifo, "")
	if err := syscall.Mkfifo(filepath.Join(fifo, "gitdir"), 0o644); err != nil {
		t.Fatal(err)
	}
	addWorktree(t, root, "big", filepath.Join(root, "big/.git"))
	put(t, root, "m/.git/worktrees/big/gitdir", filepath.Join(root, "big/.git")+"\n"+strings.Repeat("x", 5000))
	put(t, root, "big/.git", "gitdir: "+filepath.Join(root, "m/.git/worktrees/big")+"\n")
	done := make(chan []string, 1)
	go func() { done <- RepoWorktrees(filepath.Join(root, "w1")) }()
	select {
	case got := <-done:
		want := []string{filepath.Join(root, "m"), filepath.Join(root, "w1")}
		if !slices.Equal(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RepoWorktrees blocked on a FIFO gitdir")
	}
}

// A planted .git that names another repo, through commondir or a gitdir:
// line, does not make this dir a member of that repo (whole-branch review
// finding 1): root 2 stays empty, and the victim's linked worktrees too.
func TestRepoWorktreesPlantedGit(t *testing.T) {
	for _, variant := range []string{"commondir", "gitfile"} {
		t.Run(variant, func(t *testing.T) {
			root := linkedRepo(t, "w1")
			proj := mkdir(t, root, "proj")
			victim := filepath.Join(root, "m", ".git")
			switch variant {
			case "commondir":
				put(t, root, "proj/.git/HEAD", testHead)
				put(t, root, "proj/.git/commondir", victim+"\n")
			case "gitfile":
				put(t, root, "proj/.git", "gitdir: "+victim+"\n")
			}
			if got := RepoWorktrees(proj); got != nil {
				t.Errorf("%q, want nil", got)
			}
		})
	}
}

// A linked worktree whose entry's gitdir file names some other dir is not a
// member either, even when its own .git names that entry.
func TestRepoWorktreesEntryNotBack(t *testing.T) {
	root := linkedRepo(t, "w1")
	proj := mkdir(t, root, "proj")
	put(t, root, "proj/.git", "gitdir: "+filepath.Join(root, "m/.git/worktrees/w1")+"\n")
	if got := RepoWorktrees(proj); got != nil {
		t.Errorf("%q, want nil", got)
	}
}
