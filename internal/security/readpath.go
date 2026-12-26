package security

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// ErrOutside is CheckReadPath's error for a path outside every allowed root
// with no Read() allow rule. The caller words the reply (upstream index spec
// §4: v2's OUTSIDE_ROOT line).
var ErrOutside = errors.New("outside the allowed roots")

// CheckReadPath checks a path for ctx_execute's file and ctx_index's path
// (upstream index spec §4). A relative path joins the project dir. It is
// inside when insideRoot holds for one of roots, tried in order; root is the
// first that holds. Otherwise a Read() allow rule admits it with root "".
// Otherwise the error is ErrOutside. Then the Read() deny rules apply
// (checkFilePathDenyPolicy, S:1215-1241). An empty projectDir
// disables the boundary, as TS does for an unknown root.
func (p *Policy) CheckReadPath(path string, roots []string) (root string, err error) {
	rules := p.rules()
	cands := pathCandidates(path, p.projectDir)
	if p.projectDir != "" {
		raw := rawJoin(p.projectDir, path)
		if i := slices.IndexFunc(roots, func(r string) bool { return insideRoot(raw, r) }); i >= 0 {
			root = roots[i]
		} else if _, ok := matchFileRules(cands, rules, func(r *fileRules) []fileRule { return r.readAllow }); !ok {
			return "", ErrOutside
		}
	}
	if glob, ok := p.matchReadDeny(cands, rules, p.spellings(roots), false); ok {
		return "", errors.New("File access blocked by security policy: path matches Read deny pattern " + glob)
	}
	return root, nil
}

// ReadDenied is the Read() deny check alone, for the files a folder walk
// meets: the first matching glob. roots are the dirs the call may read.
func (p *Policy) ReadDenied(path string, roots ...string) (glob string, denied bool) {
	return p.matchReadDeny(pathCandidates(path, p.projectDir), p.rules(), p.spellings(roots), false)
}

// StoredReadDeny is ReadDenied for many stored files at once, each with the
// worktree it was stored from as one more root: rules and roots are read once
// and each directory is resolved and listed once, with no syscall per file. A file outside every root is matched
// from its own directory. path is absolute. It returns nil when no settings
// file has a Read() deny rule.
func (p *Policy) StoredReadDeny(roots []string) func(path, worktree string) (glob string, denied bool) {
	rules := p.rules()
	if !slices.ContainsFunc(rules, func(r *fileRules) bool { return len(r.readDeny) > 0 }) {
		return nil
	}
	base := p.spellings(roots)
	realProject, projectErr := filepath.EvalSymlinks(p.projectDir)
	spells, dirs, listed := map[string][]string{}, map[string]string{}, map[string]map[string]bool{}
	return func(path, worktree string) (string, bool) {
		spelled, ok := spells[worktree]
		if !ok {
			spelled = append(p.spellings([]string{worktree}), base...)
			spells[worktree] = spelled
		}
		path = filepath.Clean(path)
		var cands []string
		if dir := resolveDir(filepath.Dir(path), dirs); dir != "" {
			real := filepath.Join(dir, filepath.Base(path))
			links, ok := listed[dir]
			if !ok {
				links = linksIn(dir)
				listed[dir] = links
			}
			if links[strings.ToLower(filepath.Base(path))] {
				if target, err := filepath.EvalSymlinks(real); err == nil {
					real = target
				}
			}
			cands = append(cands, real)
			// Rules are anchored at the project as spelled (see pathCandidates).
			if projectErr == nil && realProject != p.projectDir && within(realProject, real, false) {
				if rel, err := filepath.Rel(realProject, real); err == nil {
					cands = append(cands, filepath.Join(p.projectDir, rel))
				}
			}
		}
		if !slices.Contains(cands, path) {
			cands = append(cands, path)
		}
		return p.matchReadDeny(cands, rules, spelled, true)
	}
}

// resolveDir is dir's realpath, "" when it does not resolve. Each new dir
// costs one lstat: its parents come from the cache.
func resolveDir(dir string, cache map[string]string) string {
	if real, ok := cache[dir]; ok {
		return real
	}
	real := dir
	if parent := filepath.Dir(dir); parent != dir {
		if real = resolveDir(parent, cache); real != "" {
			real = filepath.Join(real, filepath.Base(dir))
			switch fi, err := os.Lstat(real); {
			case err != nil:
				real = ""
			case fi.Mode()&os.ModeSymlink != 0:
				real, _ = filepath.EvalSymlinks(real) // "" when it dangles
			}
		}
	}
	cache[dir] = real
	return real
}

// linksIn is the lowercased names of the symlinks in dir.
func linksIn(dir string) map[string]bool {
	links := map[string]bool{}
	entries, _ := os.ReadDir(dir) // an unlisted dir has no known links
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 {
			links[strings.ToLower(e.Name())] = true
		}
	}
	return links
}

// spellings is the project and roots, each as given and as its realpath, in
// the form matchReadDeny compares: folded on darwin, no trailing "/".
func (p *Policy) spellings(roots []string) []string {
	var out []string
	add := func(root string) {
		if caseInsensitive {
			root = strings.ToLower(root)
		}
		out = append(out, strings.TrimSuffix(filepath.Clean(root), "/"))
	}
	for _, root := range append([]string{p.projectDir}, roots...) {
		if root == "" {
			continue
		}
		add(root)
		if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
			add(real)
		}
	}
	return out
}

// matchReadDeny is matchFileRules on the deny rules. A bare glob is anchored
// at the project, so a candidate is also given to it as its path from the
// innermost root that holds it, put under the project. With byDir, a candidate
// no root holds is matched from its own directory.
func (p *Policy) matchReadDeny(cands []string, rules []*fileRules, roots []string, byDir bool) (string, bool) {
	var moved []string
	project := strings.TrimSuffix(p.projectDir, "/")
	for _, c := range cands {
		if p.projectDir == "" || !filepath.IsAbs(c) {
			continue
		}
		lc := filepath.Clean(c)
		if caseInsensitive {
			lc = strings.ToLower(lc)
		}
		n := -1 // length of the innermost root's prefix, its "/" left out
		for _, r := range roots {
			if len(r) > n && len(lc) > len(r) && lc[len(r)] == '/' && lc[:len(r)] == r {
				n = len(r)
			}
		}
		switch {
		case slices.ContainsFunc(roots, func(r string) bool { return r == lc }):
			continue // c is a root itself
		case n < 0 && byDir:
			n = strings.LastIndexByte(lc, '/')
		case n < 0:
			continue
		}
		// Most files are under the project, where this repeats a candidate.
		if m := project + lc[n:]; m != lc && !slices.Contains(moved, m) {
			moved = append(moved, m)
		}
	}
	direct, under := foldAll(cands), foldAll(moved)
	for _, r := range rules {
		for _, fr := range r.readDeny {
			match := func(c folded) bool {
				// The literal test spares most candidates the two regexps.
				if c.low != "" && !strings.Contains(c.low, fr.lit) {
					return false
				}
				return fr.re.MatchString(c.s) || fr.dir != nil && fr.dir.MatchString(c.s)
			}
			if slices.ContainsFunc(direct, match) || fr.bare && slices.ContainsFunc(under, match) {
				return fr.glob, true
			}
		}
	}
	return "", false
}

// folded is a candidate with the form the literal test reads: lowercased on
// darwin, "" when (?i) could fold its non-ASCII letters another way.
type folded struct{ s, low string }

func foldAll(cands []string) []folded {
	out := make([]folded, len(cands))
	for i, c := range cands {
		out[i] = folded{s: c, low: c}
		if !caseInsensitive {
			continue
		}
		out[i].low = strings.ToLower(c)
		if strings.IndexFunc(c, func(r rune) bool { return r >= utf8.RuneSelf }) >= 0 {
			out[i].low = ""
		}
	}
	return out
}

// lastLiteral is the last run of glob with no wildcard, which every path the
// glob matches holds.
func lastLiteral(glob string) string {
	lit := ""
	for _, part := range strings.Split(glob, "**/") {
		for _, run := range strings.FieldsFunc(part, func(r rune) bool { return r == '*' || r == '?' }) {
			lit = run
		}
	}
	if caseInsensitive {
		lit = strings.ToLower(lit)
	}
	return lit
}

// resolveIn mirrors node's path.resolve(root, p) for an absolute root.
func resolveIn(root, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(root, p)
}

// pathCandidates ports the candidate set of evaluateFilePath
// (security.ts:628-638): the raw input, the path resolved against the project
// root, and its realpath when it exists. Backslash normalisation is dropped
// with Windows support. cmgo adds the OS-order realpath of a path with ".."
// and the project-spelled form of a realpath inside a symlinked root.
func pathCandidates(path, root string) []string {
	cands := []string{path}
	if root == "" {
		return cands
	}
	lexical := resolveIn(root, path)
	cands = append(cands, lexical)
	realRoot, rootErr := filepath.EvalSymlinks(root)
	addReal := func(real string) {
		cands = append(cands, real)
		// Rules are anchored at root as spelled; when root itself goes through
		// a symlink, also give a realpath inside it in root's spelling (R3).
		if rootErr == nil && realRoot != root {
			if rel, err := filepath.Rel(realRoot, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				cands = append(cands, filepath.Join(root, rel))
			}
		}
	}
	if real, err := filepath.EvalSymlinks(lexical); err == nil {
		addReal(real)
	}
	if raw := rawJoin(root, path); hasDotDot(raw) {
		if real, err := filepath.EvalSymlinks(raw); err == nil {
			addReal(real) // the file the OS opens (R2)
		}
	}
	return cands
}

// rawJoin joins path to root without cleaning, so ".." keeps the meaning the
// OS gives it: applied after the symlinks before it are followed.
func rawJoin(root, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return root + string(filepath.Separator) + path
}

func hasDotDot(p string) bool {
	return slices.Contains(strings.Split(p, string(filepath.Separator)), "..")
}

// matchFileRules ports the matching loop of evaluateFilePath
// (security.ts:640-655): settings files in order, then rules, then candidates.
// It returns the first matching glob.
func matchFileRules(cands []string, rules []*fileRules, pick func(*fileRules) []fileRule) (string, bool) {
	for _, r := range rules {
		for _, fr := range pick(r) {
			for _, c := range cands {
				if fr.re.MatchString(c) || fr.dir != nil && fr.dir.MatchString(c) {
					return fr.glob, true
				}
			}
		}
	}
	return "", false
}

// insideRoot reports whether rawAbs, an absolute path not yet cleaned, is
// inside root (upstream index spec §4): realpath against realpath, with no
// lexical gate, so /tmp/x is inside a root spelled /private/tmp. A root that
// is empty, relative or does not resolve admits nothing. A path that does not
// exist yet is resolved through its nearest existing ancestor (upstream
// security spec §3, C7). Lexical cleaning applies ".." before a symlink that
// precedes it; the OS does not, so a path with ".." must also resolve in OS
// order inside the root, and fails closed if it does not resolve.
func insideRoot(rawAbs, root string) bool {
	if root == "" || !filepath.IsAbs(root) {
		return false
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	if hasDotDot(rawAbs) {
		real, err := filepath.EvalSymlinks(rawAbs)
		if err != nil || !within(realRoot, real, caseInsensitive) {
			return false
		}
	}
	real, ok := realpathNearest(filepath.Clean(rawAbs))
	return ok && within(realRoot, real, caseInsensitive)
}

// realpathNearest returns the realpath of p's nearest existing ancestor,
// joined with the components below it that do not exist. It returns false
// when an entry exists but does not resolve (a dangling or looping symlink):
// its target is unknown, so it may lead outside. This goes beyond upstream v2,
// whose existsSync follows links and has the same gap.
func realpathNearest(p string) (string, bool) {
	tail := ""
	for {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(real, tail), true
		}
		if _, err := os.Lstat(p); err == nil {
			return "", false
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, tail), true
		}
		tail = filepath.Join(filepath.Base(p), tail)
		p = parent
	}
}

// within ports the inner helper of security.ts:696-713.
func within(root, cand string, fold bool) bool {
	if fold {
		root, cand = strings.ToLower(root), strings.ToLower(cand)
	}
	if root == cand {
		return true
	}
	rel, err := filepath.Rel(root, cand)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
