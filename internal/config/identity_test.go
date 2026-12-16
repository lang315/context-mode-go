package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const testHead = "ref: refs/heads/main\n"

// put writes body to root/rel, creating its dirs.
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

func mkdir(t *testing.T, root, rel string) string {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func real(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func checkIdentity(t *testing.T, name string, got Identity, key, worktree string) {
	t.Helper()
	if got.Key != NormalizeProject(key) || got.Worktree != NormalizeProject(worktree) {
		t.Errorf("%s: %+v, want Key %q Worktree %q", name, got, NormalizeProject(key), NormalizeProject(worktree))
	}
}

// fixture is a dir to resolve and the repo dir its key is.
type fixture struct{ name, dir, key, worktree string }

// fixtures builds every resolver case of the plan under one temp dir.
func fixtures(t *testing.T) []fixture {
	root := t.TempDir()
	plain := mkdir(t, root, "plain")

	put(t, root, "r/.git/HEAD", testHead)
	r := filepath.Join(root, "r")
	sub := mkdir(t, root, "r/a/b")
	if err := os.Symlink(filepath.Join(r, "a"), filepath.Join(root, "L")); err != nil {
		t.Fatal(err)
	}

	put(t, root, "lw/.git/HEAD", testHead)
	put(t, root, "lw/.git/worktrees/w/HEAD", testHead)
	put(t, root, "lw/.git/worktrees/w/commondir", "../..\n")
	put(t, root, "w/.git", "gitdir: "+filepath.Join(root, "lw/.git/worktrees/w")+"\n")

	put(t, root, "sr/.git/HEAD", testHead)
	put(t, root, "sr/.git/modules/sub/HEAD", testHead)
	put(t, root, "sr/sub/.git", "gitdir: ../.git/modules/sub\n")

	put(t, root, "r/x/.git", "gitdir: nowhere\n")

	return []fixture{
		{"plain", plain, real(t, plain), real(t, plain)},
		{"repo subdir", sub, real(t, r), real(t, r)},
		{"symlinked dir", filepath.Join(root, "L"), real(t, r), real(t, r)},
		{"linked worktree", filepath.Join(root, "w"), real(t, filepath.Join(root, "lw")), real(t, filepath.Join(root, "w"))},
		{"submodule", filepath.Join(root, "sr/sub"), real(t, filepath.Join(root, "sr/.git/modules/sub")), real(t, filepath.Join(root, "sr/sub"))},
		{"missing dir", filepath.Join(r, "a", "gone"), real(t, r), real(t, r)},
		{"git file without HEAD", filepath.Join(r, "x"), real(t, r), real(t, r)},
	}
}

func TestResolveFixtures(t *testing.T) {
	for _, f := range fixtures(t) {
		checkIdentity(t, f.name, Resolve(f.dir), f.key, f.worktree)
	}
}

func TestResolveMissingDir(t *testing.T) {
	root := t.TempDir()
	put(t, root, "r/.git/HEAD", testHead)
	r := filepath.Join(root, "r")
	mkdir(t, root, "r/a")
	checkIdentity(t, "gone", Resolve(filepath.Join(r, "a", "gone", "deeper")), real(t, r), real(t, r))
}

// A deleted cwd outside any repo keeps its own key: the realpath of its
// nearest existing parent joined with the missing tail, never the parent.
func TestResolveMissingNonGit(t *testing.T) {
	root := t.TempDir()
	want := filepath.Join(real(t, root), "gone", "deeper")
	checkIdentity(t, "gone/deeper", Resolve(filepath.Join(root, "gone", "deeper")), want, want)
}

// Resolving a key again gives the same key, except a submodule's: its key is
// a git dir holding HEAD, which upstream surface plan decision 9 relies on.
func TestResolveStable(t *testing.T) {
	for _, f := range fixtures(t) {
		k := Resolve(f.dir).Key
		if f.name == "submodule" {
			if _, err := os.Stat(filepath.Join(f.key, "HEAD")); err != nil {
				t.Errorf("submodule key %s holds no HEAD: %v", f.key, err)
			}
			continue
		}
		if again := Resolve(k).Key; again != k {
			t.Errorf("%s: Resolve(%q).Key = %q", f.name, k, again)
		}
	}
}

func TestResolveMatchesGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	root := t.TempDir()
	r, w := filepath.Join(root, "r"), filepath.Join(root, "w")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(root, "init", "-q", "r")
	git(r, "commit", "-q", "--allow-empty", "-m", "x")
	git(r, "worktree", "add", "-q", w)
	common := git(w, "rev-parse", "--path-format=absolute", "--git-common-dir")
	top := git(w, "rev-parse", "--show-toplevel")
	checkIdentity(t, "git worktree", Resolve(w), filepath.Dir(real(t, common)), real(t, top))
}

func TestLoadIdentity(t *testing.T) {
	root := t.TempDir()
	put(t, root, "r/.git/HEAD", testHead)
	a := mkdir(t, root, "r/a")
	c, err := Load(env(map[string]string{"HOME": "/h", "CMGO_PROJECT_DIR": a}), func() (string, error) { return "/c", nil })
	if err != nil {
		t.Fatal(err)
	}
	r := real(t, filepath.Join(root, "r"))
	if c.ProjectDir != a || c.ProjectKey != NormalizeProject(r) || c.Worktree != NormalizeProject(r) {
		t.Fatalf("%+v", c)
	}
}

// ownIdentity is the non-git result for dir.
func ownIdentity(t *testing.T, dir string) Identity {
	t.Helper()
	r, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Identity{Key: NormalizeProject(r), Worktree: NormalizeProject(r)}
}

// A FIFO named .git must not block Resolve, which runs on every hook.
func TestResolveFIFOGit(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, ".git")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan Identity, 1)
	go func() { done <- Resolve(dir) }()
	select {
	case got := <-done:
		if want := ownIdentity(t, dir); got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	case <-time.After(5 * time.Second):
		// Unblock the reader so the goroutine ends.
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
		t.Fatal("Resolve blocked on a FIFO .git")
	}
}

// A .git file over 4096 B is not read, even when it names a real gitdir.
func TestResolveOversizeGitFile(t *testing.T) {
	dir := t.TempDir()
	gitdir := filepath.Join(dir, "real.git")
	if err := os.MkdirAll(gitdir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(gitdir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	wt := filepath.Join(dir, "wt")
	os.MkdirAll(wt, 0o755)
	body := "gitdir: " + gitdir + "\n" + strings.Repeat("x", 4096)
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := Resolve(wt), ownIdentity(t, wt); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
