package config

import (
	"os"
	"path/filepath"
	"strings"
)

// worktreeDir is the nearest ancestor of projectDir, as given, whose realpath
// normalizes to worktree, else projectDir (upstream index spec §4 root 1).
// Worktree comes from a realpath, so a project under a link needs the realpath.
func worktreeDir(projectDir, worktree string) string {
	for d := filepath.Clean(projectDir); ; d = filepath.Dir(d) {
		if r, err := filepath.EvalSymlinks(d); err == nil && NormalizeProject(r) == worktree {
			return d
		}
		if filepath.Dir(d) == d {
			return projectDir
		}
	}
}

// RepoWorktrees is every worktree of the repo that holds worktreeDir,
// including itself, as realpaths: the main worktree, then the linked ones by
// entry name (spec §4 root 2). It reads files only and never runs git. A
// linked entry counts only when its worktree's .git points back at it, so a
// planted gitdir file grants nothing. Nil outside a repo, and nil when
// worktreeDir is not a member of the repo its .git names.
func RepoWorktrees(worktreeDir string) []string {
	gitdir := gitDirOf(worktreeDir)
	if gitdir == "" {
		return nil
	}
	common := gitdir
	if c := firstLine(filepath.Join(gitdir, "commondir")); c != "" {
		common = resolveIn(gitdir, c)
	}
	common, err := filepath.EvalSymlinks(common)
	if err != nil || !isMember(worktreeDir, gitdir, common) {
		return nil
	}
	var out []string
	if filepath.Base(common) == ".git" {
		out = append(out, filepath.Dir(common))
	}
	entries, _ := os.ReadDir(filepath.Join(common, "worktrees"))
	for _, e := range entries {
		entry := filepath.Join(common, "worktrees", e.Name())
		dotGit := firstLine(filepath.Join(entry, "gitdir"))
		if dotGit == "" {
			continue
		}
		wt := filepath.Dir(resolveIn(entry, dotGit))
		back, ok := strings.CutPrefix(firstLine(filepath.Join(wt, ".git")), "gitdir:")
		if !ok {
			continue
		}
		b, err1 := filepath.EvalSymlinks(resolveIn(wt, strings.TrimSpace(back)))
		r, err2 := filepath.EvalSymlinks(wt)
		if err1 != nil || err2 != nil || b != entry {
			continue
		}
		out = append(out, r)
	}
	return out
}

// isMember reports whether worktreeDir belongs to the repo whose common dir
// (a realpath) is common: it is the main worktree, dirname of a common dir
// named .git, or its gitdir is the entry <common>/worktrees/<name> whose
// gitdir file names worktreeDir/.git (spec §4 root 2, membership). Without
// this a planted commondir or gitdir: line would admit another repo.
func isMember(worktreeDir, gitdir, common string) bool {
	wt, err := filepath.EvalSymlinks(worktreeDir)
	if err != nil {
		return false
	}
	if filepath.Base(common) == ".git" && wt == filepath.Dir(common) {
		return true
	}
	entry, err := filepath.EvalSymlinks(gitdir)
	if err != nil || filepath.Dir(entry) != filepath.Join(common, "worktrees") {
		return false
	}
	dotGit := firstLine(filepath.Join(entry, "gitdir"))
	if dotGit == "" {
		return false
	}
	named, err1 := filepath.EvalSymlinks(resolveIn(entry, dotGit))
	own, err2 := filepath.EvalSymlinks(filepath.Join(worktreeDir, ".git"))
	return err1 == nil && err2 == nil && named == own
}
