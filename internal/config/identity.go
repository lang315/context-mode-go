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
	// A deleted cwd: the .git search starts at its nearest existing parent,
	// and tail is the missing part below it.
	start, tail := dir, ""
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if r, err := filepath.EvalSymlinks(d); err == nil {
			start = r
			tail, _ = filepath.Rel(d, filepath.Clean(dir))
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
	// No repo: the dir keys as itself, never as the existing parent, so a
	// deleted cwd does not merge into its parent's key.
	own := NormalizeProject(filepath.Join(start, tail))
	return Identity{Key: own, Worktree: own}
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

// gitFileMax caps the .git and commondir files Resolve reads.
const gitFileMax = 4096

// firstLine is the trimmed first line of a file, or "" when it cannot be read.
// Only a regular file of at most gitFileMax bytes is read: a FIFO or a link
// to a device would block or never end, and Resolve runs on every hook.
func firstLine(path string) string {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > gitFileMax {
		return ""
	}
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
