package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/lang315/context-mode-go/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// mkdirs makes each dir under root and returns root/rel of the first.
func mkdirs(t *testing.T, root string, rels ...string) string {
	t.Helper()
	for _, rel := range rels {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(root, rels[0])
}

func putFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func realDir(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLocalRootsOrder(t *testing.T) {
	root := realDir(t, t.TempDir())
	putFile(t, filepath.Join(root, "m/.git/HEAD"), "ref: refs/heads/main\n")
	for _, n := range []string{"w2", "w1"} {
		e := filepath.Join(root, "m/.git/worktrees", n)
		putFile(t, filepath.Join(e, "gitdir"), filepath.Join(root, n, ".git")+"\n")
		putFile(t, filepath.Join(e, "commondir"), "../..\n")
		putFile(t, filepath.Join(e, "HEAD"), "ref: refs/heads/"+n+"\n")
		putFile(t, filepath.Join(root, n, ".git"), "gitdir: "+e+"\n")
	}
	w1 := filepath.Join(root, "w1")
	tmp := t.TempDir()
	sid := ""
	d := &Deps{Cfg: config.Config{ProjectDir: w1, WorktreeDir: w1, ClaudeTmpDir: tmp}, Session: func() string { return sid }}
	want := []string{w1, filepath.Join(root, "m"), filepath.Join(root, "w2")}
	if got := d.localRoots(); !slices.Equal(got, want) {
		t.Fatalf("localRoots %q, want %q", got, want)
	}
	sid = "sess-1"
	sp := mkdirs(t, filepath.Join(tmp, "claude-"+strconv.Itoa(os.Getuid())), "slug/sess-1/scratchpad")
	if got := d.localRoots(); !slices.Equal(got, append(want, sp)) {
		t.Fatalf("with scratchpad: %q, want %q", got, append(want, sp))
	}
}

func TestScratchpadDir(t *testing.T) {
	uid := os.Getuid()
	base := filepath.Join(t.TempDir(), "claude-"+strconv.Itoa(uid))
	want := mkdirs(t, base, "slug/sid/scratchpad", "scratchpad", "slug/scratchpad", "slug/a/b/scratchpad", "slug/other/scratchpad")
	if got := scratchpadDir(base, uid, "sid"); got != want {
		t.Fatalf("found %q, want %q", got, want)
	}
	if got := scratchpadDir(base, uid+1, "sid"); got != "" {
		t.Errorf("another owner: %q", got)
	}
	for _, sid := range []string{"", ".", "..", "a/b", "nope"} {
		if got := scratchpadDir(base, uid, sid); got != "" {
			t.Errorf("session id %q: %q", sid, got)
		}
	}
	// Each step as a symlink to a real dir is refused.
	for _, step := range []string{"", "slug", "slug/sid", "slug/sid/scratchpad"} {
		top := filepath.Join(t.TempDir(), "claude-"+strconv.Itoa(uid))
		real := filepath.Join(t.TempDir(), "real")
		mkdirs(t, real, "slug/sid/scratchpad")
		if step == "" {
			if err := os.Symlink(real, top); err != nil {
				t.Fatal(err)
			}
		} else {
			mkdirs(t, top, filepath.Dir(step))
			if err := os.Symlink(filepath.Join(real, step), filepath.Join(top, step)); err != nil {
				t.Fatal(err)
			}
			mkdirs(t, top, "slug/sid/scratchpad")
		}
		if got := scratchpadDir(top, uid, "sid"); got != "" {
			t.Errorf("symlink at %q: %q", step, got)
		}
	}
}

func TestShortScratchpadID(t *testing.T) {
	for sid, want := range map[string]string{
		"sess-1491-a":                          "682865243779",
		"sess-1491-b":                          "818571057489",
		"sess-1491-c":                          "008529332270",
		"cff559b8-5989-4128-92c0-af594c0b533c": "612706831300",
		"SESS-1491-A":                          "682865243779",
	} {
		if got := shortScratchpadID(sid); got != want {
			t.Errorf("shortScratchpadID(%q) = %q, want %q", sid, got, want)
		}
	}
}

// Claude Code's short layout <base>/s/<id>/scratchpad (spec 7a §1).
func TestScratchpadDirShort(t *testing.T) {
	uid := os.Getuid()
	const sid, id = "sess-1491-a", "682865243779"
	newBase := func() string { return filepath.Join(t.TempDir(), "claude-"+strconv.Itoa(uid)) }
	link := func(target, at string) {
		t.Helper()
		if err := os.Symlink(target, at); err != nil {
			t.Fatal(err)
		}
	}

	base := newBase()
	want := mkdirs(t, base, "s/"+id+"/scratchpad")
	if got := scratchpadDir(base, uid, sid); got != want {
		t.Errorf("short: %q, want %q", got, want)
	}
	if got := scratchpadDir(base, uid+1, sid); got != "" {
		t.Errorf("other owner: %q", got)
	}

	base = newBase()
	want = mkdirs(t, base, "slug/"+sid+"/scratchpad", "s/"+id+"/scratchpad")
	if got := scratchpadDir(base, uid, sid); got != want {
		t.Errorf("both: %q, want long %q", got, want)
	}

	base = newBase()
	mkdirs(t, base, "s/818571057489/scratchpad")
	if got := scratchpadDir(base, uid, sid); got != "" {
		t.Errorf("other session: %q", got)
	}

	base = newBase()
	mkdirs(t, base, "s/"+id)
	link(mkdirs(t, t.TempDir(), "real"), filepath.Join(base, "s", id, "scratchpad"))
	if got := scratchpadDir(base, uid, sid); got != "" {
		t.Errorf("link pad: %q", got)
	}

	base = newBase()
	mkdirs(t, base, "s")
	realID := t.TempDir()
	mkdirs(t, realID, "scratchpad")
	link(realID, filepath.Join(base, "s", id))
	if got := scratchpadDir(base, uid, sid); got != "" {
		t.Errorf("link id: %q", got)
	}

	base = newBase()
	mkdirs(t, base, ".")
	real := t.TempDir()
	mkdirs(t, real, id+"/scratchpad")
	link(real, filepath.Join(base, "s"))
	if got := scratchpadDir(base, uid, sid); got != "" {
		t.Errorf("link s: %q", got)
	}
}

// countCalls counts the tools/call requests srv receives.
func countCalls(srv *mcp.Server) *atomic.Int32 {
	var n atomic.Int32
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				n.Add(1)
			}
			return next(ctx, method, req)
		}
	})
	return &n
}

func TestHostRootsAsk(t *testing.T) {
	hostDir := t.TempDir()
	putFile(t, filepath.Join(hostDir, "f.txt"), "host\n")
	h, srv := newHarnessWith(t, nil, hostDir)
	if v := h.Session.InitializeResult().ProtocolVersion; v != "2026-07-28" {
		t.Fatalf("in-memory protocol is %q, not 2026-07-28: stop and report", v)
	}
	calls := countCalls(srv)
	h.writeProjectFile("in.txt", "inside\n")
	for _, c := range []struct {
		file, want string
		isErr      bool
		calls      int32
	}{
		{filepath.Join(hostDir, "f.txt"), "host\n", false, 2},
		{"/etc/hosts", outsideRootLine("/etc/hosts", h.Project), true, 2},
		{"in.txt", "inside\n", false, 1},
	} {
		calls.Store(0)
		got, isErr := h.call("ctx_execute", args("language", "shell", "file", c.file, "code", `cat "$CTX_FILE"`))
		if got != c.want || isErr != c.isErr || calls.Load() != c.calls {
			t.Errorf("%s: %q (isError %v) in %d calls; want %q in %d", c.file, got, isErr, calls.Load(), c.want, c.calls)
		}
	}
}

func TestHostRootsNoCapability(t *testing.T) {
	h, srv := newHarnessWith(t, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	calls := countCalls(srv)
	got, isErr := h.call("ctx_execute", args("language", "shell", "file", "/etc/hosts", "code", "echo ran"))
	if got != outsideRootLine("/etc/hosts", h.Project) || !isErr || calls.Load() != 1 {
		t.Fatalf("%q (isError %v) in %d calls", got, isErr, calls.Load())
	}
}

func TestCallRootsNilRequest(t *testing.T) {
	if cr := callRootsOf(nil); cr.canAsk || cr.answered || cr.host != nil {
		t.Fatalf("callRootsOf(nil) = %+v", cr)
	}
	if cr := callRootsOf(&mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}); cr.canAsk || cr.answered || cr.host != nil {
		t.Fatalf("no session: %+v", cr)
	}
	h := newHarness(t, nil)
	var raw int64
	var unmeasured bool
	res := executeTool(context.Background(), h.Deps, []byte(`{"language":"shell","code":"echo ran","file":"/etc/hosts"}`), callRoots{}, &raw, &unmeasured)
	if res.InputRequests != nil || !res.IsError || textOf(res) != outsideRootLine("/etc/hosts", h.Project) {
		t.Fatalf("%+v %q", res, textOf(res))
	}
}

func TestStatsOneRowForTwoRounds(t *testing.T) {
	h := newHarness(t, nil)
	read := h.recordStats()
	if _, isErr := h.call("ctx_execute", args("language", "shell", "file", "/etc/hosts", "code", "echo ran")); !isErr {
		t.Fatal("outside file ran")
	}
	if ts := read("ctx_execute"); ts.Calls != 1 {
		t.Fatalf("ctx_execute calls %d, want 1", ts.Calls)
	}
}

func TestExecuteFileMissingInside(t *testing.T) {
	h := newHarness(t, nil)
	got, isErr := h.call("ctx_execute", args("language", "shell", "file", "new/x.txt", "code", `echo "$CTX_FILE"`))
	if got != filepath.Join(h.Project, "new/x.txt")+"\n" || isErr {
		t.Fatalf("%q (isError %v)", got, isErr)
	}
}

// textOf is the concatenated text content of res.
func textOf(res *mcp.CallToolResult) string {
	s := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			s += tc.Text
		}
	}
	return s
}

// A planted .git naming another repo does not admit that repo (whole-branch
// review finding 1).
func TestIndexPlantedGitOutside(t *testing.T) {
	for _, variant := range []string{"commondir", "gitfile"} {
		t.Run(variant, func(t *testing.T) {
			h := newHarness(t, nil)
			victim := realDir(t, t.TempDir())
			putFile(t, filepath.Join(victim, ".git", "HEAD"), "ref: refs/heads/main\n")
			secret := filepath.Join(victim, "secret.txt")
			putFile(t, secret, "TOPSECRET\n")
			switch variant {
			case "commondir":
				putFile(t, filepath.Join(h.Project, ".git", "HEAD"), "ref: refs/heads/main\n")
				putFile(t, filepath.Join(h.Project, ".git", "commondir"), filepath.Join(victim, ".git")+"\n")
			case "gitfile":
				putFile(t, filepath.Join(h.Project, ".git"), "gitdir: "+filepath.Join(victim, ".git")+"\n")
			}
			got, isErr := h.call("ctx_index", args("path", secret))
			if got != outsideRootLine(secret, h.Project) || !isErr {
				t.Fatalf("%q (isError %v)", got, isErr)
			}
		})
	}
}

// A cached scratchpad is checked again on every use: swapped for a link
// after the first hit, it admits nothing (whole-branch review finding 3).
func TestScratchpadCacheRechecked(t *testing.T) {
	h := newHarness(t, nil)
	tmp := realDir(t, t.TempDir())
	h.Deps.Cfg.ClaudeTmpDir = tmp
	h.Deps.Session = func() string { return "sid" }
	sp := mkdirs(t, filepath.Join(tmp, "claude-"+strconv.Itoa(os.Getuid())), "slug/sid/scratchpad")
	putFile(t, filepath.Join(sp, "a.txt"), "in scratch\n")
	if _, isErr := h.call("ctx_index", args("path", filepath.Join(sp, "a.txt"))); isErr {
		t.Fatal("scratchpad file refused")
	}
	outside := realDir(t, t.TempDir())
	secret := filepath.Join(outside, "secret.txt")
	putFile(t, secret, "TOPSECRET\n")
	if err := os.RemoveAll(sp); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, sp); err != nil {
		t.Fatal(err)
	}
	got, isErr := h.call("ctx_index", args("path", secret))
	if got != outsideRootLine(secret, h.Project) || !isErr {
		t.Fatalf("after swap: %q (isError %v)", got, isErr)
	}
	if got := h.Deps.scratchpad(); got != "" {
		t.Fatalf("scratchpad after swap: %q", got)
	}
}

// The short-layout twin of TestScratchpadCacheRechecked: a kept short pad
// swapped for a link drops out of localRoots.
func TestScratchpadCacheRecheckedShort(t *testing.T) {
	h := newHarness(t, nil)
	tmp := realDir(t, t.TempDir())
	h.Deps.Cfg.ClaudeTmpDir = tmp
	h.Deps.Session = func() string { return "sess-1491-a" }
	sp := mkdirs(t, filepath.Join(tmp, "claude-"+strconv.Itoa(os.Getuid())), "s/682865243779/scratchpad")
	if !slices.Contains(h.Deps.localRoots(), sp) {
		t.Fatalf("short pad not a root: %q", h.Deps.localRoots())
	}
	if err := os.RemoveAll(sp); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir(t, t.TempDir()), sp); err != nil {
		t.Fatal(err)
	}
	if got := h.Deps.localRoots(); slices.Contains(got, sp) {
		t.Fatalf("after swap: %q", got)
	}
}

// A retry that carries requestState "roots" counts as answered even when the
// client sent no roots key, so the server never asks twice in one call
// (whole-branch review finding 6).
func TestCallRootsRequestStateAnswered(t *testing.T) {
	_, srv := newHarnessWith(t, nil)
	var ss *mcp.ServerSession
	for s := range srv.Sessions() {
		ss = s
	}
	first := callRootsOf(&mcp.CallToolRequest{Session: ss, Params: &mcp.CallToolParamsRaw{Name: "ctx_index"}})
	if !first.canAsk || first.answered {
		t.Fatalf("first round: %+v", first)
	}
	retry := callRootsOf(&mcp.CallToolRequest{Session: ss, Params: &mcp.CallToolParamsRaw{Name: "ctx_index", RequestState: "roots", InputResponses: mcp.InputResponseMap{}}})
	if retry.canAsk || !retry.answered || retry.host != nil {
		t.Fatalf("retry without a roots key: %+v", retry)
	}
}
