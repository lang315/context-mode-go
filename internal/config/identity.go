package config

import (
	"os"
	"path/filepath"
	"strings"
)

// Identity is where a project's rows belong (upstream surface spec §3.4).
type Identity struct {
	Key      string // NormalizeProject(repo dir)
	Worktree string // NormalizeProject(dir holding .git), or of the start dir
}

// Resolve reads files only; it never spawns git and never fails, since it
// runs on every hook (spec §3.4 steps 2-5).
func Resolve(dir string) Identity {
	start := dir
	for d := dir; ; d = filepath.Dir(d) { // a deleted cwd: its nearest existing parent
		if r, err := filepath.EvalSymlinks(d); err == nil {
			start = r
			break
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	for cur := start; ; cur = filepath.Dir(cur) {
		if gitdir := gitDirOf(cur); gitdir != "" {
			common := gitdir
			if c := firstLine(filepath.Join(gitdir, "commondir")); c != "" {
				common = resolveIn(gitdir, c)
			}
			if r, err := filepath.EvalSymlinks(common); err == nil {
				common = r
			} else {
				common = gitdir
			}
			repo := common
			if filepath.Base(common) == ".git" {
				repo = filepath.Dir(common)
			}
			return Identity{Key: NormalizeProject(repo), Worktree: NormalizeProject(cur)}
		}
		if filepath.Dir(cur) == cur {
			break
		}
	}
	return Identity{Key: NormalizeProject(start), Worktree: NormalizeProject(start)}
}

// gitDirOf is the gitdir named by dir/.git (a directory, or a file holding
// "gitdir: <path>"), or "" when there is none or it holds no HEAD.
func gitDirOf(dir string) string {
	p := filepath.Join(dir, ".git")
	fi, err := os.Stat(p)
	if err != nil {
		return ""
	}
	gitdir := p
	if !fi.IsDir() {
		line, ok := strings.CutPrefix(firstLine(p), "gitdir:")
		if !ok || strings.TrimSpace(line) == "" {
			return ""
		}
		gitdir = resolveIn(dir, strings.TrimSpace(line))
	}
	if _, err := os.Stat(filepath.Join(gitdir, "HEAD")); err != nil {
		return ""
	}
	return gitdir
}

// firstLine is the trimmed first line of a file, or "" when it cannot be read.
func firstLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

// resolveIn is p made absolute against base.
func resolveIn(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}
