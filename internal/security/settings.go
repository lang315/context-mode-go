// Package security ports context-mode's server-side deny firewall
// (src/security.ts and its wiring in src/server.ts).
package security

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/lang315/context-mode-go/internal/config"
)

// caseInsensitive mirrors TS `process.platform === "darwin"` (win32 dropped).
// It applies to Bash deny, the project boundary, Read allow and Read deny.
var caseInsensitive = runtime.GOOS == "darwin"

// bashRule is one `Bash(glob)` entry; pattern is the full entry text.
type bashRule struct {
	pattern string
	re      *regexp.Regexp
}

// fileRule is one `Read(glob)` entry; glob is the text inside the parens.
// dir, set for deny rules only, matches what is inside a directory the glob
// names, as in gitignore.
// bare marks an un-anchored deny glob, which also covers every other root a
// call may read.
type fileRule struct {
	glob string
	re   *regexp.Regexp
	dir  *regexp.Regexp
	bare bool
	lit  string // lastLiteral of a deny glob
}

// fileRules holds the rules parsed from one settings file.
type fileRules struct {
	bashDeny  []bashRule
	bashAsk   []bashRule // read by EvaluateCommand only
	bashAllow []bashRule // read by EvaluateCommand only
	readDeny  []fileRule
	readAllow []fileRule
}

type cacheEntry struct {
	mtime time.Time
	size  int64
	rules *fileRules // nil when the file could not be read or parsed
}

// Policy evaluates commands and paths against Claude Code settings files.
type Policy struct {
	projectDir string
	claudeDir  string
	home       string // expands "~/" in Read rules
	warn       io.Writer

	mainOnce sync.Once
	main     string // see mainCheckout

	mu    sync.Mutex
	cache map[string]cacheEntry
}

// NewPolicy returns a Policy reading settings under projectDir and
// home/.claude. An empty projectDir or home skips the files rooted there.
func NewPolicy(projectDir, home string) *Policy {
	claudeDir := ""
	if home != "" {
		claudeDir = filepath.Join(home, ".claude")
	}
	return NewPolicyDir(projectDir, claudeDir, home)
}

// NewPolicyDir is NewPolicy with the Claude config dir given directly, for
// when $CLAUDE_CONFIG_DIR moves the global settings.json away from ~/.claude.
// home only expands "~/" in Read rules.
func NewPolicyDir(projectDir, claudeDir, home string) *Policy {
	return &Policy{projectDir: projectDir, claudeDir: claudeDir, home: home, warn: os.Stderr, cache: map[string]cacheEntry{}}
}

// settingsPaths ports readBashPolicies / readToolPermissionPatterns file order
// (security.ts:363-394, 426-490). Only the claude global is read, from the
// Claude config dir (cmgo follows CLAUDE_CONFIG_DIR, as install does): adapter
// globals are dropped (spec §4.5). base is where a "/x" Read rule of that
// file is rooted (upstream security spec §3).
func (p *Policy) settingsPaths() []settingsPath {
	var paths []settingsPath
	if p.projectDir != "" {
		paths = append(paths,
			settingsPath{filepath.Join(p.projectDir, ".claude", "settings.local.json"), p.projectDir},
			settingsPath{filepath.Join(p.projectDir, ".claude", "settings.json"), p.projectDir})
	}
	// Claude Code keeps local settings at the main checkout; its "/x" rules
	// apply to the session's own checkout.
	if m := p.mainCheckout(); m != "" {
		paths = append(paths, settingsPath{filepath.Join(m, ".claude", "settings.local.json"), p.projectDir})
	}
	if p.claudeDir != "" {
		paths = append(paths, settingsPath{filepath.Join(p.claudeDir, "settings.json"), p.claudeDir})
	}
	return paths
}

type settingsPath struct{ path, base string }

// mainCheckout is the root of the repo that holds projectDir, when that is
// another dir than projectDir and not home: the main checkout of a linked
// worktree, or the parent of a subdirectory session. A submodule or a bare
// repo's worktree has no main checkout; its own root is used. The path is lowercased on
// darwin (config.Resolve), which the default APFS volume opens alike.
func (p *Policy) mainCheckout() string {
	p.mainOnce.Do(func() {
		if p.projectDir == "" {
			return
		}
		norm := func(dir string) string {
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				dir = real
			}
			return config.NormalizeProject(dir)
		}
		id := config.Resolve(p.projectDir)
		root := id.Key
		if _, err := os.Stat(filepath.Join(root, ".git")); err != nil { // Key is a gitdir
			root = id.Worktree
		}
		if root != norm(p.projectDir) && (p.home == "" || root != norm(p.home)) {
			p.main = root
		}
	})
	return p.main
}

// rules returns the parsed rules of every readable settings file in
// precedence order. Each file costs one stat; it is re-parsed only when its
// mtime or size changes.
func (p *Policy) rules() []*fileRules {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []*fileRules
	for _, sp := range p.settingsPaths() {
		path := sp.path
		fi, err := os.Stat(path)
		if err != nil {
			delete(p.cache, path)
			continue // missing file: silently skipped, as in TS
		}
		e, ok := p.cache[path]
		if !ok || !e.mtime.Equal(fi.ModTime()) || e.size != fi.Size() {
			e = cacheEntry{mtime: fi.ModTime(), size: fi.Size()}
			r, err := parseSettingsFile(path, sp.base, p.projectDir, p.home)
			if err != nil {
				// Fail-open like TS; warn once per file version, not per call.
				fmt.Fprintf(p.warn, "context-mode: ignoring settings file %s: %v\n", path, err)
			} else {
				e.rules = r
			}
			p.cache[path] = e
		}
		if e.rules != nil {
			out = append(out, e.rules)
		}
	}
	return out
}

// toolPattern ports parseToolPattern (security.ts:37-44).
var toolPattern = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^(\w+)\((.+)\)$`) })

// everyBash is the bare `Bash` rule.
var everyBash = bashRule{pattern: "Bash", re: regexp.MustCompile(`(?s)`)}

// parseSettingsFile ports readSingleSettings + readToolPermissionPatterns
// extractGlobs (security.ts:321-351, 434-461): permissions.deny Bash()/Read(),
// permissions.allow Bash()/Read() and permissions.ask Bash() entries are kept.
// Unlike TS, a leading UTF-8 BOM is dropped (upstream security spec §5), and
// Read globs are anchored with expandReadGlob before compiling (spec §3).
func parseSettingsFile(path, base, project, home string) (*fileRules, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	root, _ := doc.(map[string]any)
	perms, _ := root["permissions"].(map[string]any)
	r := &fileRules{}
	for _, entry := range stringsOf(perms["deny"]) {
		switch entry { // a bare tool name matches every call
		case "Bash":
			r.bashDeny = append(r.bashDeny, everyBash)
			continue
		case "Read":
			r.readDeny = append(r.readDeny, fileRule{glob: "**", re: fileGlobToRegex("**", false)})
			continue
		}
		m := toolPattern().FindStringSubmatch(entry)
		if m == nil {
			continue
		}
		switch m[1] {
		case "Bash":
			r.bashDeny = append(r.bashDeny, bashRule{pattern: entry, re: globToRegex(m[2], caseInsensitive)})
		case "Read":
			// Intentional difference from TS (server.ts:1222 folds only on win32): fold on darwin so .ENV cannot bypass Read(.env) on APFS.
			if g := expandReadGlob(m[2], base, project, home, true); g != "" {
				globs := []string{g}
				if strings.HasPrefix(m[2], "/") || strings.HasPrefix(m[2], "~/") {
					if real := realGlob(g); real != g {
						globs = append(globs, real)
					}
				}
				for _, g := range globs {
					r.readDeny = append(r.readDeny, fileRule{glob: m[2], re: fileGlobToRegex(g, caseInsensitive),
						lit:  lastLiteral(strings.TrimSuffix(g, "/")),
						dir:  fileGlobToRegex(strings.TrimSuffix(g, "/")+"/**", caseInsensitive),
						bare: isBare(m[2])})
				}
			}
		}
	}
	for _, entry := range stringsOf(perms["allow"]) {
		m := toolPattern().FindStringSubmatch(entry)
		if m == nil {
			continue
		}
		switch m[1] {
		case "Bash":
			r.bashAllow = append(r.bashAllow, bashRule{pattern: entry, re: globToRegex(m[2], caseInsensitive)})
		case "Read":
			if g := expandReadGlob(m[2], base, project, home, false); g != "" {
				r.readAllow = append(r.readAllow, fileRule{glob: m[2], re: fileGlobToRegex(g, caseInsensitive)})
			}
		}
	}
	for _, entry := range stringsOf(perms["ask"]) {
		if entry == "Bash" {
			r.bashAsk = append(r.bashAsk, everyBash)
		}
		if m := toolPattern().FindStringSubmatch(entry); m != nil && m[1] == "Bash" {
			r.bashAsk = append(r.bashAsk, bashRule{pattern: entry, re: globToRegex(m[2], caseInsensitive)})
		}
	}
	return r, nil
}

// stringsOf returns the string elements of a JSON array, skipping the rest.
func stringsOf(v any) []string {
	arr, _ := v.([]any)
	var out []string
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// globToRegex follows Claude Code's Bash rule semantics (spec §2), not
// security.ts:69-90: only a trailing ":*" is a prefix rule, ^head(\s.*)?$.
// A trailing " *" also matches the bare head, ^head([ \t].*)?$, when the head
// has no other *; the separator is a space or a tab, not \s, because a newline
// ends a command. Any other ":" is literal. * becomes .* and crosses newlines; ?
// and the rest are literal.
func globToRegex(glob string, fold bool) *regexp.Regexp {
	var expr string
	head := glob[:max(len(glob)-2, 0)]
	if strings.HasSuffix(glob, ":*") {
		expr = `^` + convertGlobPart(head) + `(\s.*)?$`
	} else if strings.HasSuffix(glob, " *") && !strings.Contains(head, "*") {
		expr = `^` + convertGlobPart(head) + `([ \t].*)?$`
	} else {
		expr = `^` + convertGlobPart(glob) + `$`
	}
	if fold {
		expr = `(?is)` + expr
	} else {
		expr = `(?s)` + expr
	}
	return regexp.MustCompile(expr)
}

// convertGlobPart ports security.ts:56-60.
func convertGlobPart(glob string) string {
	return strings.ReplaceAll(regexp.QuoteMeta(glob), `\*`, `.*`)
}

// fileGlobToRegex ports security.ts:101-135: ** spans directories, * and ?
// stay within one path segment.
func fileGlobToRegex(glob string, fold bool) *regexp.Regexp {
	var b strings.Builder
	for i := 0; i < len(glob); {
		switch {
		case glob[i] == '*' && i+1 < len(glob) && glob[i+1] == '*':
			if i+2 < len(glob) && glob[i+2] == '/' {
				b.WriteString(`(.*/)?`)
				i += 3
			} else {
				b.WriteString(`.*`)
				i += 2
			}
		case glob[i] == '*':
			b.WriteString(`[^/]*`)
			i++
		case glob[i] == '?':
			b.WriteString(`[^/]`)
			i++
		default:
			b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
			i++
		}
	}
	expr := `^` + b.String() + `$`
	if fold {
		expr = `(?i)` + expr
	}
	return regexp.MustCompile(expr)
}
