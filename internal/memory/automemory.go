// Package memory finds Claude Code's auto-memory files of a project, which
// ctx_search timeline lists.
package memory

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// autoMemoryMaxBytes: files above this size are skipped (AM:139).
const autoMemoryMaxBytes = 1_000_000

// ProjectSlug is Claude Code's directory name for a project under
// <claude dir>/projects: the absolute dir with every character other than an
// ASCII letter or digit replaced by "-" (one "-" per character).
func ProjectSlug(projectDir string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, projectDir)
}

// MemoryFile is one auto-memory file: its label, text and mtime.
type MemoryFile struct {
	Label, Text string
	Mod         time.Time
}

// AutoMemoryFiles reads <projectDir>/CLAUDE.md, <claudeDir>/CLAUDE.md and the
// *.md files of Claude Code's memory dir for the project, in that order,
// skipping any that cannot be read. claudeDir is config.Config.ClaudeDir
// ($CLAUDE_CONFIG_DIR, else ~/.claude). TS read <configDir>/memory/<hash>/,
// a dir Claude Code does not write (spec §3.3).
func AutoMemoryFiles(projectDir, claudeDir string) []MemoryFile {
	type candidate struct{ path, label string }
	cands := []candidate{{filepath.Join(projectDir, "CLAUDE.md"), "project/CLAUDE.md"}}
	if claudeDir != projectDir { // AM:103, no duplicate label
		cands = append(cands, candidate{filepath.Join(claudeDir, "CLAUDE.md"), "user/CLAUDE.md"})
	}
	memDir := filepath.Join(claudeDir, "projects", ProjectSlug(projectDir), "memory")
	entries, _ := os.ReadDir(memDir) // sorted by name; a missing dir has no entries
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".md") {
			cands = append(cands, candidate{filepath.Join(memDir, e.Name()), "memory/" + e.Name()})
		}
	}
	var out []MemoryFile
	for _, c := range cands {
		if b, mtime, ok := readMemoryFile(c.path); ok {
			out = append(out, MemoryFile{Label: c.label, Text: string(b), Mod: mtime})
		}
	}
	return out
}

// readMemoryFile reads a regular file of at most autoMemoryMaxBytes. The path
// may be a symlink; what it points at must be a regular file, because opening
// a FIFO blocks and a device such as /dev/zero never ends. The read is capped
// too, in case the file grows after the stat.
func readMemoryFile(path string) (b []byte, mtime time.Time, ok bool) {
	info, err := os.Stat(path) // follows symlinks
	if err != nil || !info.Mode().IsRegular() || info.Size() > autoMemoryMaxBytes {
		return nil, time.Time{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() { // swapped since the stat
		return nil, time.Time{}, false
	}
	b, err = io.ReadAll(io.LimitReader(f, autoMemoryMaxBytes+1))
	if err != nil || len(b) > autoMemoryMaxBytes {
		return nil, time.Time{}, false
	}
	return b, info.ModTime(), true
}
