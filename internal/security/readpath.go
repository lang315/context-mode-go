package security

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// CheckReadPath ports the ctx_execute_file path checks (server.ts:2118-2123),
// now made for ctx_execute's file argument:
// first the project boundary with its Read() allow exception
// (checkProjectBoundary, server.ts:1184-1209), then the Read() deny rules
// (checkFilePathDenyPolicy, server.ts:1215-1241). The error text is the TS
// message. projectDir is expected to be absolute (config.Load: config.go:46);
// an empty projectDir disables the boundary, as TS does for an unknown root.
func (p *Policy) CheckReadPath(path string) error {
	rules := p.rules()
	cands := pathCandidates(path, p.projectDir)
	if !isPathInsideProject(path, p.projectDir, caseInsensitive) {
		if _, ok := matchFileRules(cands, rules, func(r *fileRules) []fileRule { return r.readAllow }); !ok {
			return fmt.Errorf(`File access blocked: "%s" resolves outside the project root `+
				`(%s). context-mode confines ctx_execute's file argument to the workspace so it `+
				`cannot be used to bypass the host's sandbox/permission controls (issue #852). `+
				`To intentionally process a file outside the project, add a host allow rule, `+
				`e.g. "permissions": { "allow": ["Read(%s)"] } in your settings.`, path, p.projectDir,
				// "//" marks an absolute Read rule (spec §3); TS suggested the bare path.
				"/"+resolveIn(p.projectDir, path))
		}
	}
	if glob, ok := matchFileRules(cands, rules, func(r *fileRules) []fileRule { return r.readDeny }); ok {
		return errors.New("File access blocked by security policy: path matches Read deny pattern " + glob)
	}
	return nil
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

// isPathInsideProject ports security.ts:686-730: the resolved path must be
// inside root, and its realpath inside root's realpath (symlink escape).
// Unlike TS, a path that does not exist yet is resolved through its nearest
// existing ancestor (upstream security spec §3, C7).
func isPathInsideProject(path, root string, fold bool) bool {
	if root == "" {
		return true
	}
	root = filepath.Clean(root)
	lexical := resolveIn(root, path)
	if !within(root, lexical, fold) {
		return false
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return true
	}
	// Lexical cleaning applies ".." before a symlink that precedes it; the OS
	// does not. Resolve the raw path in OS order, and fail closed if it does
	// not resolve.
	if raw := rawJoin(root, path); hasDotDot(raw) {
		real, err := filepath.EvalSymlinks(raw)
		if err != nil || !within(realRoot, real, fold) {
			return false
		}
	}
	real, ok := realpathNearest(lexical)
	return ok && within(realRoot, real, fold)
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
