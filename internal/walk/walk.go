// Package walk lists the files of a folder for ctx_index, honouring nested
// .gitignore files (upstream index spec §3, a port of U:index/walk.ts).
package walk

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf16"
)

// File is one file found: Rel is relative to the walk root with "/"
// separators; Abs is the path to open.
type File struct{ Rel, Abs string }

// found is a file with its dir segments, for compareFound.
type found struct {
	dir  []string
	name string
	abs  string
}

// Dir walks root, a realpath, and returns its regular files in compareFound
// order. A link is followed only when it resolves inside contain; .git
// entries, ignored entries, unreadable dirs and entries that are neither
// regular files nor dirs (FIFO, socket, device) are skipped. A dir already on
// the walk, by realpath, is not entered twice. There is no count or size cap
// (Q47).
func Dir(root, contain string) []File {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil
	}
	realContain, _ := filepath.EvalSymlinks(contain)
	w := &walker{contain: realContain, seen: map[string]bool{realRoot: true}}
	w.visit(realRoot, nil, nil)
	slices.SortFunc(w.found, compareFound)
	out := make([]File, len(w.found))
	for i, f := range w.found {
		out[i] = File{Rel: strings.Join(append(slices.Clone(f.dir), f.name), "/"), Abs: f.abs}
	}
	return out
}

type walker struct {
	contain string // realpath; "" follows no link
	seen    map[string]bool
	found   []found
}

func (w *walker) visit(abs string, rel []string, parent []rule) {
	entries, err := os.ReadDir(abs)
	if err != nil {
		return // unreadable subdir: skipped
	}
	rules := parent
	for _, e := range entries {
		if e.Name() == ".gitignore" && e.Type().IsRegular() {
			rules = append(slices.Clip(parent), readRules(filepath.Join(abs, ".gitignore"), rel)...)
			break
		}
	}
	for _, e := range entries {
		if e.Name() == ".git" {
			continue
		}
		path := filepath.Join(abs, e.Name())
		isDir, isFile := e.IsDir(), e.Type().IsRegular()
		key := path
		if e.Type()&os.ModeSymlink != 0 {
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil || w.contain == "" || !within(w.contain, resolved) {
				continue // dangling, or outside the containment root
			}
			fi, err := os.Stat(resolved)
			if err != nil {
				continue
			}
			isDir, isFile = fi.IsDir(), fi.Mode().IsRegular()
			key = resolved
		}
		segs := append(slices.Clone(rel), e.Name())
		if ignored(rules, segs, isDir) {
			continue
		}
		switch {
		case isFile:
			w.found = append(w.found, found{dir: rel, name: e.Name(), abs: path})
		case isDir:
			if key == path {
				if r, err := filepath.EvalSymlinks(path); err == nil {
					key = r
				}
			}
			if w.seen[key] {
				continue // a link back to a dir already on this walk
			}
			w.seen[key] = true
			w.visit(path, segs, rules)
		}
	}
}

// compareFound is U:index/walk.ts compareFound: dir segments first, segment
// by segment, a shorter dir list first; then the file name; JS string order.
func compareFound(a, b found) int {
	for i := range min(len(a.dir), len(b.dir)) {
		if c := jsCompare(a.dir[i], b.dir[i]); c != 0 {
			return c
		}
	}
	if len(a.dir) != len(b.dir) {
		return len(a.dir) - len(b.dir)
	}
	return jsCompare(a.name, b.name)
}

// jsCompare orders strings by UTF-16 code units, as JS "<" does.
func jsCompare(a, b string) int {
	return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
}

// within reports whether cand, a realpath, is root or below it; darwin folds
// case (APFS default), as the read-path check does.
func within(root, cand string) bool {
	if runtime.GOOS == "darwin" {
		root, cand = strings.ToLower(root), strings.ToLower(cand)
	}
	rel, err := filepath.Rel(root, cand)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
