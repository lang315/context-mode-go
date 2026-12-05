package walk

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ignoredBy parses body as one .gitignore at base (a "/"-joined dir, "" for
// the walk root) and reports whether path is ignored.
func ignoredBy(body, base, path string, isDir bool) bool {
	var b []string
	if base != "" {
		b = strings.Split(base, "/")
	}
	return ignored(parseRules(body, b), strings.Split(path, "/"), isDir)
}

func TestIgnoreRules(t *testing.T) {
	for _, c := range []struct {
		name, body, base, path string
		dir, want              bool
	}{
		{"plain", "a.txt", "", "a.txt", false, true},
		{"trailing CR", "a.txt\r", "", "a.txt", false, true},
		{"trailing spaces trimmed", "a.txt  ", "", "a.txt", false, true},
		{"escaped trailing space kept", `a\ `, "", "a ", false, true},
		{"escaped trailing space not trimmed", `a\ `, "", "a", false, false},
		{"comment", "#a.txt", "", "#a.txt", false, false},
		{"escaped hash", `\#a.txt`, "", "#a.txt", false, true},
		{"escaped bang", `\!a.txt`, "", "!a.txt", false, true},
		{"negation", "*.txt\n!keep.txt", "", "keep.txt", false, false},
		{"negation other", "*.txt\n!keep.txt", "", "drop.txt", false, true},
		{"dir only skips file", "out/", "", "out", false, false},
		{"dir only matches dir", "out/", "", "out", true, true},
		{"anchored at base", "/a.txt", "", "sub/a.txt", false, false},
		{"anchored root", "/a.txt", "", "a.txt", false, true},
		{"unanchored any depth", "a.txt", "", "x/y/a.txt", false, true},
		{"star one segment", "*.txt", "", "x/a.txt", false, true},
		{"star not across slash", "x*/a.txt", "", "xy/z/a.txt", false, false},
		{"question mark", "a?.txt", "", "ab.txt", false, true},
		{"question mark one char", "a?.txt", "", "a.txt", false, false},
		{"escaped star literal", `a\*`, "", "a*", false, true},
		{"escaped star not glob", `a\*`, "", "ab", false, false},
		{"double star zero segments", "a/**/b", "", "a/b", false, true},
		{"double star many segments", "a/**/b", "", "a/x/y/b", false, true},
		{"trailing double star needs one", "build/**", "", "build", true, false},
		{"trailing double star inside", "build/**", "", "build/x.txt", false, true},
		{"re-include under dir/**", "build/**\n!build/keep.txt", "", "build/keep.txt", false, false},
		{"last match wins", "!a.txt\na.txt", "", "a.txt", false, true},
		{"based at child", "x.log", "sub", "x.log", false, false},
		{"based at child match", "x.log", "sub", "sub/x.log", false, true},
		{"blank line", "\n\n", "", "a", false, false},
	} {
		if got := ignoredBy(c.body, c.base, c.path, c.dir); got != c.want {
			t.Errorf("%s: %q at %q on %q (dir %v) = %v, want %v", c.name, c.body, c.base, c.path, c.dir, got, c.want)
		}
	}
}

// Many "**" against a deep path stay fast: matching is memoised (whole-branch
// review finding 4). Unmemoised, 10 "**" over 24 levels takes minutes.
func TestStarStarDeepPathFast(t *testing.T) {
	rules := parseRules(strings.Repeat("**/", 10)+"zzz", nil)
	segs := make([]string, 24)
	for i := range segs {
		segs[i] = "d"
	}
	start := time.Now()
	if ignored(rules, segs, false) {
		t.Fatal("d/.../d matched **/.../zzz")
	}
	if el := time.Since(start); el > 50*time.Millisecond {
		t.Fatalf("took %v", el)
	}
	segs[23] = "zzz"
	if !ignored(rules, segs, false) {
		t.Fatal("d/.../zzz not matched")
	}
	// "**" between literals is not merged away: only the memo keeps it fast.
	rules = parseRules(strings.Repeat("**/d/", 10)+"zzz", nil)
	segs[23] = "d"
	start = time.Now()
	if ignored(rules, segs, false) {
		t.Fatal("d/.../d matched **/d/.../zzz")
	}
	if el := time.Since(start); el > 50*time.Millisecond {
		t.Fatalf("separated: took %v", el)
	}
}

// Consecutive "**" are one: "a/**/**" still needs one segment below a.
func TestStarStarMerged(t *testing.T) {
	if r, _ := parseRule("**/**/a/**/**", nil); !slices.Equal(r.parts, []string{"**", "a", "**"}) {
		t.Fatalf("parts %q", r.parts)
	}
	rules := parseRules("a/**/**", nil)
	if ignored(rules, []string{"a"}, true) || !ignored(rules, []string{"a", "b"}, false) {
		t.Fatal("a/**/** matches like a/**")
	}
}

// readRules opens without blocking and reads only a regular file (whole-branch
// review finding 5).
func TestReadRulesFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), ".gitignore")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan []rule, 1)
	go func() { done <- readRules(fifo, nil) }()
	select {
	case r := <-done:
		if r != nil {
			t.Fatalf("%v", r)
		}
	case <-time.After(5 * time.Second):
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
		t.Fatal("readRules blocked on a FIFO")
	}
}
