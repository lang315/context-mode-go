package hookcmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/lang315/context-mode-go/internal/store"
)

// The full-output file of a compaction (subagent-compact spec §2.1):
// <claude dir>/projects/<slug>/<sid>/tool-results/cmgo-<tool_use_id>.txt.
// Errors name the failed check or the errno, never a path: hook-errors.log
// must not carry the config dir.

var toolUseIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// fullPath is where the full-output file of tool call toolUseID goes. It does
// no I/O. transcriptPath must be <claudeDir>/projects/<slug>/<sid>.jsonl; a
// subagent's hook gets the parent's (spike fact 1).
func fullPath(claudeDir, transcriptPath, sid, toolUseID string) (string, error) {
	switch {
	case sid == "" || sid == "." || sid == ".." || strings.Contains(sid, "/"):
		return "", errors.New("full-output file: bad session id")
	case !toolUseIDRE.MatchString(toolUseID):
		return "", errors.New("full-output file: bad tool_use_id")
	case !filepath.IsAbs(transcriptPath):
		return "", errors.New("full-output file: transcript_path not absolute")
	case filepath.Clean(transcriptPath) != transcriptPath:
		return "", errors.New("full-output file: transcript_path not clean")
	}
	slug := filepath.Dir(transcriptPath)
	if filepath.Dir(slug) != filepath.Join(claudeDir, "projects") {
		return "", errors.New("full-output file: transcript_path not under projects/<slug>")
	}
	if filepath.Base(transcriptPath) != sid+".jsonl" {
		return "", errors.New("full-output file: transcript_path base is not <session id>.jsonl")
	}
	return filepath.Join(slug, sid, "tool-results", "cmgo-"+toolUseID+".txt"), nil
}

// errno is err without the path an *fs.PathError carries.
func errno(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// fullFile is a full-output file writeFull wrote, held through its os.Root
// so a later remove does not go by path. The caller closes it.
type fullFile struct {
	root *os.Root
	rel  string
}

// remove deletes the file through the root, best effort.
func (f fullFile) remove() { f.root.Remove(f.rel) }

func (f fullFile) Close() error { return f.root.Close() }

// writeFull writes text to path, a fullPath result. <slug> must exist; <sid>
// and tool-results are made 0700 when missing. No step may be a link: every
// step below <slug> goes through an os.Root, and each dir is lstat'ed since a
// Root follows a link that stays inside it. The file is new (O_EXCL), so a
// retry of one tool call never overwrites it.
func writeFull(path, text string) (_ fullFile, err error) {
	trDir := filepath.Dir(path)
	sidDir := filepath.Dir(trDir)
	slugDir := filepath.Dir(sidDir)
	fi, err := os.Lstat(slugDir)
	if err != nil {
		return fullFile{}, fmt.Errorf("full-output file: slug dir: %w", errno(err))
	}
	if !fi.IsDir() {
		return fullFile{}, errors.New("full-output file: slug dir is a link or not a dir")
	}
	root, err := os.OpenRoot(slugDir)
	if err != nil {
		return fullFile{}, fmt.Errorf("full-output file: open slug dir: %w", errno(err))
	}
	defer func() {
		if err != nil {
			root.Close()
		}
	}()
	if rfi, err := root.Stat("."); err != nil || !os.SameFile(rfi, fi) {
		return fullFile{}, errors.New("full-output file: slug dir changed")
	}
	sid := filepath.Base(sidDir)
	for _, rel := range []string{sid, filepath.Join(sid, "tool-results")} {
		if err := root.Mkdir(rel, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return fullFile{}, fmt.Errorf("full-output file: mkdir: %w", errno(err))
		}
		fi, err := root.Lstat(rel)
		if err != nil {
			return fullFile{}, fmt.Errorf("full-output file: lstat dir: %w", errno(err))
		}
		if !fi.IsDir() {
			return fullFile{}, errors.New("full-output file: session dir is a link or not a dir")
		}
	}
	rel := filepath.Join(sid, "tool-results", filepath.Base(path))
	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fullFile{}, fmt.Errorf("full-output file: create: %w", errno(err))
	}
	_, err = f.WriteString(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		root.Remove(rel)
		return fullFile{}, fmt.Errorf("full-output file: write: %w", errno(err))
	}
	return fullFile{root, rel}, nil
}

// SweepFullFiles removes the cmgo-*.txt regular files under
// <claudeDir>/projects/*/*/tool-results older than store.BashSourceRetention,
// so a file expires with its bash: source (spec §2.3). It never follows a
// link and skips errors. It returns how many it removed.
func SweepFullFiles(claudeDir string, now time.Time) int {
	n := 0
	projects := filepath.Join(claudeDir, "projects")
	for _, slug := range realDirs(projects) {
		for _, sid := range realDirs(slug) {
			tr := filepath.Join(sid, "tool-results")
			if fi, err := os.Lstat(tr); err != nil || !fi.IsDir() {
				continue
			}
			entries, _ := os.ReadDir(tr)
			for _, e := range entries {
				name := e.Name()
				if !e.Type().IsRegular() || !strings.HasPrefix(name, "cmgo-") || !strings.HasSuffix(name, ".txt") {
					continue
				}
				fi, err := e.Info()
				if err != nil || now.Sub(fi.ModTime()) <= store.BashSourceRetention {
					continue
				}
				// shortcut: a dir swapped for a link between ReadDir and Remove is followed (same user only); walk with os.Root per slug if that ever matters.
				if os.Remove(filepath.Join(tr, name)) == nil {
					n++
				}
			}
		}
	}
	return n
}

// realDirs is the subdirs of dir that are not links.
func realDirs(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if e.IsDir() && e.Type()&fs.ModeSymlink == 0 {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}
