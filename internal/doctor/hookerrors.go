package doctor

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	hookErrorsTail   = 64 << 10
	hookErrorsWindow = 24 * time.Hour
	hookErrorsCut    = 200 // characters of the newest line shown
)

// checkHookErrors counts the lines of the last 64 KiB of hook-errors.log
// whose RFC 3339 timestamp is within 24 h of now (PR 5 spec §3.6). A first
// partial line, a line without a timestamp and a line that is not UTF-8
// are skipped.
func checkHookErrors(dataDir string, now time.Time) string {
	path := filepath.Join(dataDir, "hook-errors.log")
	none := "[OK] Hook errors: none in the last 24 h"
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return none
	}
	if err != nil {
		return fmt.Sprintf("[WARN] Hook errors: could not read %s — %v", path, err)
	}
	defer f.Close()
	off, err := f.Seek(-hookErrorsTail, io.SeekEnd)
	if err != nil { // shorter than the tail
		off, err = f.Seek(0, io.SeekStart)
	}
	var b []byte
	if err == nil {
		b, err = io.ReadAll(f)
	}
	if err != nil {
		return fmt.Sprintf("[WARN] Hook errors: could not read %s — %v", path, err)
	}
	if off > 0 { // the tail starts mid-line: drop that line
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return none
		}
		b = b[i+1:]
	}
	n, last := 0, ""
	for line := range strings.SplitSeq(string(b), "\n") {
		ts, _, _ := strings.Cut(line, " ")
		t, err := time.Parse(time.RFC3339, ts)
		if err != nil || !utf8.ValidString(line) || now.Sub(t) > hookErrorsWindow {
			continue
		}
		n, last = n+1, line
	}
	if n == 0 {
		return none
	}
	if r := []rune(last); len(r) > hookErrorsCut {
		last = string(r[:hookErrorsCut])
	}
	return fmt.Sprintf("[WARN] Hook errors: %d in the last 24 h; last: %s — see %s", n, last, path)
}
