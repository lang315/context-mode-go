package doctor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/store"
)

func mkfile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func realN(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return config.NormalizeProject(r)
}

// repoFixture is a repo r with subdir r/a, a submodule git dir and a bare repo.
func repoFixture(t *testing.T) (root string) {
	root = t.TempDir()
	mkfile(t, filepath.Join(root, "r/.git/HEAD"), "ref: refs/heads/main\n")
	mkfile(t, filepath.Join(root, "r/.git/modules/sub/HEAD"), "ref: refs/heads/main\n")
	mkfile(t, filepath.Join(root, "r/sub/.git"), "gitdir: ../.git/modules/sub\n")
	mkfile(t, filepath.Join(root, "x/repo.git/HEAD"), "ref: refs/heads/main\n")
	if err := os.MkdirAll(filepath.Join(root, "r/a"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestPlanRemap(t *testing.T) {
	root := repoFixture(t)
	sub := realN(t, filepath.Join(root, "r/.git/modules/sub"))
	bare := realN(t, filepath.Join(root, "x/repo.git"))
	a := realN(t, filepath.Join(root, "r/a"))
	r := realN(t, filepath.Join(root, "r"))
	m, missing := PlanRemap([]string{sub, bare, a, r, "/gone/path/nowhere"})
	if missing != 1 || len(m) != 1 || m[0] != (store.Remap{Old: a, New: r, Worktree: r}) {
		t.Fatalf("plan %+v, missing %d", m, missing)
	}
}

func seedDB(t *testing.T, path string, keys ...string) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, k := range keys {
		if _, err := st.Index(store.Key{Project: k, Worktree: k}, "x", []store.Chunk{{Title: "T", Content: "c"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPlanRemapSkipsRepoKeys(t *testing.T) {
	root := repoFixture(t)
	db := filepath.Join(t.TempDir(), "cmgo.db")
	seedDB(t, db, realN(t, filepath.Join(root, "r/.git/modules/sub")), realN(t, filepath.Join(root, "x/repo.git")))
	if got := checkProjectKeys(db); got != "[OK] Project keys" {
		t.Fatalf("%q", got)
	}
}

func TestDoctorProjectKeys(t *testing.T) {
	root := repoFixture(t)
	db := filepath.Join(t.TempDir(), "cmgo.db")
	seedDB(t, db, realN(t, filepath.Join(root, "r")), "/gone/path/nowhere")
	if got := checkProjectKeys(db); got != "[OK] Project keys" {
		t.Fatalf("no remappable key: %q", got)
	}
	seedDB(t, db, realN(t, filepath.Join(root, "r/a")))
	if got := checkProjectKeys(db); got != "[WARN] Project keys: 1 key(s) from older versions. Fix: run cmgo install" {
		t.Fatalf("one old key: %q", got)
	}
}
