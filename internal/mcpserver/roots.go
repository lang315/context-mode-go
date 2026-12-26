package mcpserver

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/security"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// rootDir is allowed root 1, the worktree in its on-disk spelling (upstream
// index spec §4): labels and the OUTSIDE_ROOT line use it.
func (d *Deps) rootDir() string {
	if d.Cfg.WorktreeDir != "" {
		return d.Cfg.WorktreeDir
	}
	return d.Cfg.ProjectDir
}

// localRoots is allowed roots 1, 2 and 4 in that order (spec §4): the
// worktree, the repo's other worktrees, and the session scratchpad when found
// (long or short layout, spec 7a §1).
func (d *Deps) localRoots() []string {
	var out []string
	first := d.rootDir()
	if first != "" {
		out = append(out, first)
	}
	firstReal, _ := filepath.EvalSymlinks(first)
	for _, w := range config.RepoWorktrees(first) {
		if config.NormalizeProject(w) != config.NormalizeProject(firstReal) {
			out = append(out, w)
		}
	}
	if sp := d.scratchpad(); sp != "" {
		out = append(out, sp)
	}
	return out
}

// scratchpad is this session's scratchpad dir, or "". A found dir is kept per
// session id; a miss is not, so a scratchpad made later is still found
// (upstream index plan decision 5). A kept dir is checked again on each use
// and dropped when any of its steps fails, so a later swap to a link admits
// nothing.
func (d *Deps) scratchpad() string {
	sid := d.session()
	if sid == "" {
		return ""
	}
	uid := os.Getuid()
	d.scratchMu.Lock()
	defer d.scratchMu.Unlock()
	if dir, ok := d.scratchDirs[sid]; ok {
		sess := filepath.Dir(dir)
		slug := filepath.Dir(sess)
		if ownedDir(filepath.Dir(slug), uid) && ownedDir(slug, uid) && ownedDir(sess, uid) && ownedDir(dir, uid) {
			return dir
		}
		delete(d.scratchDirs, sid)
	}
	dir := scratchpadDir(filepath.Join(d.Cfg.ClaudeTmpDir, "claude-"+strconv.Itoa(uid)), uid, sid)
	if dir != "" {
		if d.scratchDirs == nil {
			d.scratchDirs = map[string]string{}
		}
		d.scratchDirs[sid] = dir
	}
	return dir
}

// scratchpadDir finds <base>/<slug>/<sessionID>/scratchpad (spec §4 root 4),
// else Claude Code's short <base>/s/<shortScratchpadID>/scratchpad (spec 7a
// §1, U:src/entries/server.ts:182-211). base is the claude-<uid> dir. Every
// step is lstat'ed: a real dir, not a link, owned by uid. It returns "" when
// none is found or the session id could name another dir.
func scratchpadDir(base string, uid int, sessionID string) string {
	if sessionID == "" || sessionID == "." || sessionID == ".." || strings.Contains(sessionID, "/") {
		return ""
	}
	if !ownedDir(base, uid) {
		return ""
	}
	entries, _ := os.ReadDir(base)
	for _, e := range entries {
		slug := filepath.Join(base, e.Name())
		sess := filepath.Join(slug, sessionID)
		sp := filepath.Join(sess, "scratchpad")
		if ownedDir(slug, uid) && ownedDir(sess, uid) && ownedDir(sp, uid) {
			return sp
		}
	}
	short := filepath.Join(base, "s")
	id := filepath.Join(short, shortScratchpadID(sessionID))
	sp := filepath.Join(id, "scratchpad")
	if ownedDir(short, uid) && ownedDir(id, uid) && ownedDir(sp, uid) {
		return sp
	}
	return ""
}

// shortScratchpadID is the 12-digit dir name Claude Code gives a session in
// the short layout: the first 8 bytes of SHA-256 of the lowercased id, big
// endian, mod 10^12 (U:src/entries/server.ts:209-211).
func shortScratchpadID(sessionID string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(sessionID)))
	return fmt.Sprintf("%012d", binary.BigEndian.Uint64(sum[:8])%1_000_000_000_000)
}

// ownedDir reports whether p, lstat'ed, is a real dir (not a link) owned by uid.
func ownedDir(p string, uid int) bool {
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

// callRoots is what one tool call knows of the host's roots (spec §4 root
// 3): canAsk when the client declared roots and this call carries no answer;
// answered when it carries one; host the answer's file:// roots as paths.
type callRoots struct {
	canAsk   bool
	answered bool
	host     []string
}

// callRootsOf reads the host roots state of req. A nil request, session or
// InitializeParams gives the zero value: no ask, no host roots.
func callRootsOf(req *mcp.CallToolRequest) callRoots {
	if req == nil || req.Session == nil || req.Params == nil {
		return callRoots{}
	}
	ip := req.Session.InitializeParams()
	// In go-sdk v1.8.0 Capabilities.Roots is a struct, never nil (#607).
	if ip == nil || ip.Capabilities == nil || ip.Capabilities.RootsV2 == nil {
		return callRoots{}
	}
	// A retry of our ask (requestState "roots") is answered even with no roots
	// key, so one call never asks twice.
	resp, ok := req.Params.InputResponses["roots"]
	if !ok && req.Params.RequestState != "roots" {
		return callRoots{canAsk: true}
	}
	cr := callRoots{answered: true}
	if lr, ok := resp.(*mcp.ListRootsResult); ok {
		for _, r := range lr.Roots {
			if p := fileURIPath(r.URI); p != "" {
				cr.host = append(cr.host, p)
			}
		}
	}
	return cr
}

// fileURIPath is the absolute path of a file:// URI on this host, or "".
func fileURIPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || !filepath.IsAbs(u.Path) {
		return ""
	}
	return filepath.Clean(u.Path)
}

// askRoots is the multi round-trip result that asks the client for its roots
// (spec §4 root 3, the 2026-12-05 roots spike).
func askRoots() *mcp.CallToolResult {
	return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"roots": &mcp.ListRootsParams{}}, RequestState: "roots"}
}

// readRoots is the local roots, plus the host's when the call holds its answer.
func (d *Deps) readRoots(cr callRoots) []string {
	roots := d.localRoots()
	if cr.answered {
		roots = append(roots, cr.host...)
	}
	return roots
}

// checkPath checks path against the local roots, then, when the call holds
// the host's answer, the host roots too. A path outside them all asks the
// host once when it can; it never asks twice in one call.
func (d *Deps) checkPath(path string, cr callRoots) (root string, ask *mcp.CallToolResult, err error) {
	roots := d.readRoots(cr)
	root, err = d.Policy.CheckReadPath(path, roots)
	if errors.Is(err, security.ErrOutside) && cr.canAsk {
		return "", askRoots(), nil
	}
	return root, nil, err
}
