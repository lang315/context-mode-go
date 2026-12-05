package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lang315/context-mode-go/internal/fetch"
	"github.com/lang315/context-mode-go/internal/security"
)

// The pinned v2 lines (upstream index plan, Global Constraints).
const (
	wantOneOf       = "Pass exactly one of path, content, url. Fix: drop the extra field."
	wantInvalidPath = "Invalid argument path. Fix: pass an existing file or folder."
)

// rows runs a count query on the harness DB.
func (h *harness) rows(q string, args ...any) int {
	h.t.Helper()
	db, err := sql.Open("sqlite3", "file:"+h.Deps.Cfg.DBPath+"?mode=ro")
	if err != nil {
		h.t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// indexArgs is a ctx_index argument object.
func indexArgs(kv ...string) string {
	m := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func (h *harness) wantIndex(argsJSON, want string, wantErr bool) string {
	h.t.Helper()
	got, isErr := h.call("ctx_index", argsJSON)
	if got != want || isErr != wantErr {
		h.t.Errorf("%s: %q (isError %v), want %q (isError %v)", argsJSON, got, isErr, want, wantErr)
	}
	return got
}

func TestIndexOneOf(t *testing.T) {
	h := newHarness(t, nil)
	h.wantIndex(`{}`, wantOneOf, true)
	h.wantIndex(indexArgs("path", "a.txt", "content", "x"), wantOneOf, true)
	h.wantIndex(indexArgs("content", "x", "url", "https://example.com"), wantOneOf, true)
	h.wantIndex(indexArgs("content", ""), "Indexed 1 source(s), 0 chunk(s) from s1. Label: content", false)
}

func TestIndexContent(t *testing.T) {
	h := newHarness(t, nil)
	h.wantIndex(indexArgs("content", "alpha beta"), "Indexed 1 source(s), 1 chunk(s) from s1. Label: content", false)
	if n := h.rows("SELECT count(*) FROM source_text WHERE source_id = 1"); n != 0 {
		t.Error("plain content wrote a source_text row")
	}
	md := "# A\n\npara\n\n# B\n\nmore\n"
	h.wantIndex(indexArgs("content", md, "source", "md"), "Indexed 1 source(s), 2 chunk(s) from s2. Label: md", false)
	if n := h.rows("SELECT count(*) FROM source_text WHERE source_id = 2 AND body = ?", md); n != 1 {
		t.Error("markdown content has no source_text row")
	}
}

func TestIndexPathFile(t *testing.T) {
	h := newHarness(t, nil)
	h.writeProjectFile("ix/one.txt", "alpha one\n")
	h.wantIndex(indexArgs("path", "ix/one.txt"), "Indexed 1 source(s), 1 chunk(s) from s1. Label: ix/one.txt", false)
	h.wantIndex(indexArgs("path", "ix/one.txt", "source", "mine"), "Indexed 1 source(s), 1 chunk(s) from s2. Label: mine (file: ix/one.txt)", false)
	h.wantIndex(indexArgs("path", filepath.Join(h.Project, "ix/one.txt")), "Indexed 1 source(s), 1 chunk(s) from s3. Label: ix/one.txt", false)
}

func TestIndexPathFolderForms(t *testing.T) {
	h := newHarness(t, nil)
	h.writeProjectFile("ix/single/only.txt", "only\n")
	h.writeProjectFile("ix/two/a.txt", "a\n")
	h.writeProjectFile("ix/two/b.txt", "b\n")
	h.writeProjectFile("ix/mixed/good.txt", "good\n")
	h.writeProjectFile("ix/mixed/bad.bin", "\xff\xfe\x00")
	h.writeProjectFile("ix/ign/.gitignore", "*.log\n")
	h.writeProjectFile("ix/ign/x.log", "x\n")
	if err := os.MkdirAll(filepath.Join(h.Project, "ix/emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.wantIndex(indexArgs("path", "ix/single"), "Indexed 1 source(s), 1 chunk(s) from s1. Label: ix/single/only.txt", false)
	h.wantIndex(indexArgs("path", "ix/two"), "Indexed 2 source(s), 2 chunk(s) from ix/two.", false)
	h.wantIndex(indexArgs("path", "ix/mixed"), "Indexed 1 source(s), 1 chunk(s) from s4. Label: ix/mixed", false)
	h.wantIndex(indexArgs("path", "ix/emptydir"), "Indexed 0 source(s), 0 chunk(s) from ix/emptydir.", false)
	// The .gitignore file itself is indexed, as in v2 (golden p-tree).
	h.wantIndex(indexArgs("path", "ix/ign"), "Indexed 1 source(s), 1 chunk(s) from s5. Label: ix/ign/.gitignore", false)
}

func TestIndexPathMissing(t *testing.T) {
	h := newHarness(t, nil)
	h.wantIndex(indexArgs("path", "ix/nope.txt"), wantInvalidPath, true)
	h.wantIndex(indexArgs("path", "/etc/hosts"), outsideRootLine("/etc/hosts", h.Deps.Cfg.WorktreeDir), true)
	out := t.TempDir()
	putFile(t, filepath.Join(h.Project, ".claude/settings.json"), `{"permissions":{"allow":["Read(/`+out+`/**)"]}}`)
	missing := filepath.Join(out, "nope.txt")
	h.wantIndex(indexArgs("path", missing), outsideRootLine(missing, h.Deps.Cfg.WorktreeDir), true)
	// An existing file admitted by the allow rule is stored.
	putFile(t, filepath.Join(out, "ok.txt"), "ok\n")
	if got, isErr := h.call("ctx_index", indexArgs("path", filepath.Join(out, "ok.txt"))); isErr || !strings.HasPrefix(got, "Indexed 1 source(s), 1 chunk(s) from s1. Label: ../") {
		t.Errorf("allowed outside file: %q (isError %v)", got, isErr)
	}
}

func TestIndexPathFIFO(t *testing.T) {
	h := newHarness(t, nil)
	if err := syscall.Mkfifo(filepath.Join(h.Project, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.wantIndex(indexArgs("path", "fifo"), wantInvalidPath, true)
}

// Review Focus 2: path "." from a subdir walks it with worktree labels; ".."
// is the worktree itself, whose .git is skipped.
func TestIndexPathDot(t *testing.T) {
	h := newHarness(t, nil)
	h.writeProjectFile(".git/HEAD", "ref: refs/heads/main\n")
	h.writeProjectFile("top.txt", "top\n")
	h.writeProjectFile("sub/a.txt", "a\n")
	h.writeProjectFile("sub/b.txt", "b\n")
	sub := filepath.Join(h.Project, "sub")
	h.Deps.Cfg.ProjectDir = sub
	h.Deps.Policy = security.NewPolicy(sub, h.Home)
	h.wantIndex(indexArgs("path", "."), "Indexed 2 source(s), 2 chunk(s) from ..", false)
	if n := h.rows("SELECT count(*) FROM sources WHERE label IN ('sub/a.txt', 'sub/b.txt')"); n != 2 {
		t.Errorf("%d sub/ labels, want 2", n)
	}
	h.wantIndex(indexArgs("path", ".."), "Indexed 3 source(s), 3 chunk(s) from ...", false)
	if n := h.rows("SELECT count(*) FROM sources WHERE label LIKE '%.git%'"); n != 0 {
		t.Errorf("%d .git sources", n)
	}
	if n := h.rows("SELECT count(*) FROM sources WHERE label = 'top.txt'"); n != 1 {
		t.Error("top.txt not stored")
	}
}

// Review Focus 3.
func TestIndexPathTwiceReplaces(t *testing.T) {
	h := newHarness(t, nil)
	h.writeProjectFile("ix/one.txt", "alpha one\n")
	h.wantIndex(indexArgs("path", "ix/one.txt"), "Indexed 1 source(s), 1 chunk(s) from s1. Label: ix/one.txt", false)
	h.wantIndex(indexArgs("path", "ix/one.txt"), "Indexed 1 source(s), 1 chunk(s) from s2. Label: ix/one.txt", false)
	if n := h.rows("SELECT count(*) FROM sources WHERE label = 'ix/one.txt'"); n != 1 {
		t.Fatalf("%d sources", n)
	}
}

func TestIndexHTMLFile(t *testing.T) {
	h := newHarness(t, nil)
	html := "<html><body><h1>Title</h1><p>body text</p></body></html>"
	h.writeProjectFile("page.html", html)
	md, err := fetch.HTMLToMarkdown(html)
	if err != nil {
		t.Fatal(err)
	}
	if got, isErr := h.call("ctx_index", indexArgs("path", "page.html")); isErr || !strings.HasPrefix(got, "Indexed 1 source(s), ") {
		t.Fatalf("%q (isError %v)", got, isErr)
	}
	if n := h.rows("SELECT count(*) FROM source_text WHERE source_id = 1 AND body = ?", md); n != 1 {
		t.Error("the converted Markdown is not the source text")
	}
	cs, err := h.Deps.Store.SourceChunks(1)
	if err != nil || len(cs) == 0 || !strings.Contains(cs[0].Content, "body text") {
		t.Errorf("chunks %+v, %v", cs, err)
	}
}

func TestIndexOrderedReadExact(t *testing.T) {
	h := newHarness(t, nil)
	md := "# A\n\npara one\n\n\n## B\n\n```go\nx := 1\n```\n\ntail\n"
	txt := "line one\n\nline three\n"
	h.writeProjectFile("d.md", md)
	h.writeProjectFile("t.txt", txt)
	for name, body := range map[string]string{"d.md": md, "t.txt": txt} {
		if _, isErr := h.call("ctx_index", indexArgs("path", name)); isErr {
			t.Fatalf("%s not indexed", name)
		}
		if got := readOrdered(t, h, name, len(body)); got != body {
			t.Errorf("%s read back %q, want %q", name, got, body)
		}
	}
}

// A file a deny rule skips in a walk is neither counted nor named (Q51).
func TestIndexDeny(t *testing.T) {
	h := newHarness(t, nil)
	h.writeSettings("Read(secret.txt)")
	h.writeProjectFile("secret.txt", "s\n")
	h.writeProjectFile("dd/secret.txt", "s\n")
	h.writeProjectFile("dd/ok.txt", "ok\n")
	h.wantIndex(indexArgs("path", "secret.txt"), "File access blocked by security policy: path matches Read deny pattern secret.txt", true)
	if got := h.wantIndex(indexArgs("path", "dd"), "Indexed 1 source(s), 1 chunk(s) from s1. Label: dd/ok.txt", false); strings.Contains(got, "secret") {
		t.Errorf("reply names the denied file: %q", got)
	}
	if n := h.rows("SELECT count(*) FROM sources WHERE label LIKE '%secret%'"); n != 0 {
		t.Error("a denied file was stored")
	}

	h2 := newHarness(t, nil)
	h2.writeSettings("Read(secret.txt)")
	h2.writeProjectFile("dd/secret.txt", "s\n")
	if got := h2.wantIndex(indexArgs("path", "dd"), "Indexed 0 source(s), 0 chunk(s) from dd.", false); strings.Contains(got, "secret") {
		t.Errorf("reply names the denied file: %q", got)
	}
}

func TestIndexHostRoot(t *testing.T) {
	hostDir := t.TempDir()
	putFile(t, filepath.Join(hostDir, "h.txt"), "host\n")
	h, _ := newHarnessWith(t, nil, hostDir)
	abs := filepath.Join(hostDir, "h.txt")
	rel, err := filepath.Rel(h.Deps.Cfg.WorktreeDir, abs)
	if err != nil {
		t.Fatal(err)
	}
	h.wantIndex(indexArgs("path", abs), "Indexed 1 source(s), 1 chunk(s) from s1. Label: "+filepath.ToSlash(rel), false)
	if !strings.HasPrefix(rel, "../") {
		t.Errorf("label %q is not a ../ path", rel)
	}
}

func TestIndexStatsBytes(t *testing.T) {
	h := newHarness(t, nil)
	read := h.recordStats()
	body := strings.Repeat("word ", 1000)
	h.writeProjectFile("big.txt", body)
	got, isErr := h.call("ctx_index", indexArgs("path", "big.txt"))
	if isErr {
		t.Fatal(got)
	}
	if ts := read("ctx_index"); ts.Calls != 1 || ts.BytesKept != int64(len(body)-len(got)) {
		t.Fatalf("%+v, want kept %d", ts, len(body)-len(got))
	}
}

func TestPathLabelOf(t *testing.T) {
	for _, c := range []struct{ wt, abs, want string }{
		{"/w/Proj", "/w/Proj/a/b.txt", "a/b.txt"},
		{"/w/Proj", "/w/Proj", "."},
		{"/w/Proj", "/w/other/x.txt", "../other/x.txt"},
		{"/w/Proj", "/w/Projects/x.txt", "../Projects/x.txt"},
	} {
		if got := pathLabelOf(c.wt, c.abs); got != c.want {
			t.Errorf("pathLabelOf(%q, %q) = %q, want %q", c.wt, c.abs, got, c.want)
		}
	}
	if runtime.GOOS == "darwin" {
		if got := pathLabelOf("/w/Proj", "/w/PROJ/Sub/a.txt"); got != "Sub/a.txt" {
			t.Errorf("case folded: %q", got)
		}
	}
}

// A deny rule written on a link's name holds in a folder walk too: the walk
// checks the spelling the user gave as well as the realpath (whole-branch
// review finding 2).
func TestIndexDenyLinkSpelling(t *testing.T) {
	h := newHarness(t, nil)
	h.writeSettings("Read(./ln/**)")
	h.writeProjectFile("real/secret.txt", "TOPSECRET\n")
	h.writeProjectFile("real/ok.txt", "ok\n")
	if err := os.Symlink(filepath.Join(h.Project, "real"), filepath.Join(h.Project, "ln")); err != nil {
		t.Fatal(err)
	}
	h.wantIndex(indexArgs("path", "ln/secret.txt"), "File access blocked by security policy: path matches Read deny pattern ./ln/**", true)
	h.wantIndex(indexArgs("path", "ln"), "Indexed 0 source(s), 0 chunk(s) from ln.", false)
	if n := h.rows("SELECT count(*) FROM sources WHERE label LIKE 'ln/%'"); n != 0 {
		t.Errorf("%d files stored through the denied link", n)
	}
}

// A cancelled call stops before the next item and stores nothing more
// (whole-branch review finding 4).
func TestStoreItemsCancelled(t *testing.T) {
	h := newHarness(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	read := false
	items := []indexItem{{label: "x", kind: "text", read: func() (string, bool) { read = true; return "x\n", true }}}
	res, _ := storeItems(ctx, h.Deps, items, "x", "")
	if textOf(res) != cancelledLine || !res.IsError || read {
		t.Fatalf("%q (isError %v), read %v", textOf(res), res.IsError, read)
	}
	if n := h.rows("SELECT count(*) FROM sources"); n != 0 {
		t.Fatalf("%d sources stored", n)
	}
}

// readUTF8 opens without blocking and reads only a regular file, so a path
// swapped for a FIFO after the check cannot hang the call (whole-branch
// review finding 5).
func TestReadUTF8FIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "f")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	type result struct {
		text string
		ok   bool
	}
	done := make(chan result, 1)
	go func() { text, ok := readUTF8(fifo)(); done <- result{text, ok} }()
	select {
	case r := <-done:
		if r.text != "" || r.ok {
			t.Fatalf("(%q, %v)", r.text, r.ok)
		}
	case <-time.After(5 * time.Second):
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
		t.Fatal("readUTF8 blocked on a FIFO")
	}
}
