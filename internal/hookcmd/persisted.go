package hookcmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"
)

// persistedMaxBytes caps a persisted Bash output cmgo reads (PR 4 spec §7, Q62).
const persistedMaxBytes = 1 << 20

var errPersistedOutside = errors.New("persisted output path is outside this session's tool-results dir")

// readPersisted reads the file Claude Code persisted a large Bash output to
// (PR 4 spec §7 steps 1-2). It must be <claudeDir>/projects/<slug>/<sid>/
// tool-results/<file>, a regular file of at most persistedMaxBytes with no
// link anywhere below projects, holding UTF-8.
// outside is true only for a path that breaks containment (the session id,
// the lexical shape, a link, the realpath); the caller logs those. A missing
// file, another kind of file, a size over the cap, a read error and
// non-UTF-8 content fail silently.
func readPersisted(path, claudeDir, sid string) (text string, ok, outside bool) {
	if sid == "" || strings.Contains(sid, "/") {
		return "", false, true
	}
	projects := filepath.Join(claudeDir, "projects")
	// Every step uses the cleaned path, so a "dir/link/.." the kernel would
	// resolve through the link never reaches the file calls.
	path = filepath.Clean(path)
	rel, err := filepath.Rel(projects, path)
	if err != nil {
		return "", false, true
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 4 || parts[1] != sid || parts[2] != "tool-results" {
		return "", false, true
	}
	for _, p := range parts {
		if p == "" || p == ".." || p == "." {
			return "", false, true
		}
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return "", false, false
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "", false, true
	}
	if !fi.Mode().IsRegular() || fi.Size() > persistedMaxBytes {
		return "", false, false
	}
	realFile, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false, false
	}
	realProjects, err := filepath.EvalSymlinks(projects)
	if err != nil {
		return "", false, false
	}
	// No link anywhere below projects: a <sid> or tool-results dir that links
	// to another session's dir must not pass.
	if realFile != filepath.Join(append([]string{realProjects}, parts...)...) {
		return "", false, true
	}
	// O_NOFOLLOW: a file swapped for a link after the checks is not followed.
	// O_NONBLOCK: a file swapped for a FIFO must not block the hook.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false, false
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return "", false, false
	}
	b, err := io.ReadAll(io.LimitReader(f, persistedMaxBytes+1))
	if err != nil || len(b) > persistedMaxBytes || !utf8.Valid(b) {
		return "", false, false
	}
	return string(b), true, false
}
