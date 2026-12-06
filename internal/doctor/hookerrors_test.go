package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var errNow = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

// errLine is a hook-errors.log line written at errNow minus ago.
func errLine(ago time.Duration, msg string) string {
	return errNow.Add(-ago).Format(time.RFC3339) + " pid=1 posttooluse: " + msg + "\n"
}

func TestHookErrors(t *testing.T) {
	dir := t.TempDir()
	if got, want := checkHookErrors(dir, errNow), "[OK] Hook errors: none in the last 24 h"; got != want {
		t.Fatalf("missing file: %q", got)
	}
	path := filepath.Join(dir, "hook-errors.log")
	os.WriteFile(path, []byte(errLine(30*time.Hour, "old")+errLine(2*time.Hour, "first")+errLine(time.Hour, "second")), 0o644)
	want := "[WARN] Hook errors: 2 in the last 24 h; last: " + strings.TrimSuffix(errLine(time.Hour, "second"), "\n") + " — see " + path
	if got := checkHookErrors(dir, errNow); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	os.WriteFile(path, []byte(errLine(30*time.Hour, "old")), 0o644)
	if got := checkHookErrors(dir, errNow); got != "[OK] Hook errors: none in the last 24 h" {
		t.Fatalf("only old lines: %q", got)
	}
	long := strings.TrimSuffix(errLine(time.Minute, strings.Repeat("é", 300)), "\n")
	os.WriteFile(path, []byte(long+"\n"), 0o644)
	want = "[WARN] Hook errors: 1 in the last 24 h; last: " + string([]rune(long)[:200]) + " — see " + path
	if got := checkHookErrors(dir, errNow); got != want {
		t.Fatalf("long line:\ngot  %q\nwant %q", got, want)
	}
	if os.WriteFile(filepath.Join(dir, "hook-errors.log.1"), []byte(errLine(time.Minute, "rotated")), 0o644); checkHookErrors(dir, errNow) != want {
		t.Fatal("read the rotated log")
	}
}

// Review Focus 5: a first partial line in the 64 KiB tail, a line without a
// timestamp and a line of invalid UTF-8 are skipped.
func TestHookErrorsBadLines(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	// A recent line that starts before the tail: only its end is in the
	// last 64 KiB, so it must not count.
	b.WriteString(errLine(time.Minute, strings.Repeat("x", 70<<10)))
	b.WriteString("no timestamp here\n")
	b.WriteString(errLine(time.Minute, "bad \xff\xfe utf8"))
	b.WriteString("garbled 2026-13-45T99:00:00Z\n")
	b.WriteString(errLine(time.Minute, "good"))
	b.WriteString("no newline at the end")
	os.WriteFile(filepath.Join(dir, "hook-errors.log"), []byte(b.String()), 0o644)
	want := "[WARN] Hook errors: 1 in the last 24 h; last: " + strings.TrimSuffix(errLine(time.Minute, "good"), "\n") + " — see " + filepath.Join(dir, "hook-errors.log")
	if got := checkHookErrors(dir, errNow); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}
