package walk

import (
	"strings"
	"testing"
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
