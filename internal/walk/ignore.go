package walk

import (
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"unicode/utf16"
)

// rule is one .gitignore line (U:index/walk.ts Rule).
type rule struct {
	base     []string // segments of the dir holding the .gitignore, relative to the walk root
	parts    []string // pattern segments
	negate   bool
	dirOnly  bool
	anchored bool // leading "/": matches from base only; otherwise at any depth below base
}

// readRules reads the .gitignore at file, based at base. Only a regular file
// is read: a FIFO would block.
func readRules(file string, base []string) []rule {
	b, err := ReadRegular(file)
	if err != nil {
		return nil
	}
	return parseRules(string(b), base)
}

// errNotRegular is ReadRegular's error for a path that is not a regular file.
var errNotRegular = errors.New("not a regular file")

// ReadRegular reads path when the opened file is a regular file. It opens
// without blocking and checks the open file, so a path swapped for a FIFO
// after an earlier check cannot hang the read.
func ReadRegular(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return io.ReadAll(f)
}

func parseRules(body string, base []string) []rule {
	var out []rule
	for _, raw := range strings.Split(body, "\n") {
		if r, ok := parseRule(raw, base); ok {
			out = append(out, r)
		}
	}
	return out
}

// parseRule is U:index/walk.ts parseRule.
func parseRule(raw string, base []string) (rule, bool) {
	line := strings.TrimSuffix(raw, "\r")
	end := len(line)
	for end > 0 && line[end-1] == ' ' && !(end > 1 && line[end-2] == '\\') {
		end--
	}
	line = line[:end]
	if line == "" || strings.HasPrefix(line, "#") {
		return rule{}, false
	}
	negate := strings.HasPrefix(line, "!")
	if negate {
		line = line[1:]
	} else if strings.HasPrefix(line, `\#`) || strings.HasPrefix(line, `\!`) {
		line = line[1:]
	}
	dirOnly := strings.HasSuffix(line, "/")
	if dirOnly {
		line = line[:len(line)-1]
	}
	anchored := strings.HasPrefix(line, "/")
	if anchored {
		line = line[1:]
	}
	var parts []string
	for _, p := range strings.Split(line, "/") {
		// Consecutive "**" match as one; merging keeps matching cheap.
		if p != "" && !(p == "**" && len(parts) > 0 && parts[len(parts)-1] == "**") {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return rule{}, false
	}
	return rule{base: base, parts: parts, negate: negate, dirOnly: dirOnly, anchored: anchored}, true
}

// ignored reports whether segs (relative to the walk root) is excluded: the
// last matching rule wins.
func ignored(rules []rule, segs []string, isDir bool) bool {
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		if r.dirOnly && !isDir {
			continue
		}
		if matches(r, segs) {
			return !r.negate
		}
	}
	return false
}

func matches(r rule, segs []string) bool {
	if len(segs) <= len(r.base) {
		return false
	}
	for i, b := range r.base {
		if segs[i] != b {
			return false
		}
	}
	m := &segMatcher{pat: r.parts, segs: segs, memo: make([]int8, (len(r.parts)+1)*(len(segs)+1))}
	if r.anchored {
		return m.match(0, len(r.base))
	}
	for from := len(r.base); from < len(segs); from++ {
		if m.match(0, from) {
			return true
		}
	}
	return false
}

// segMatcher matches pattern segments against path segments. Results are
// memoised on (pattern index, segment index), so many "**" stay
// O(pattern×path²) instead of exponential.
type segMatcher struct {
	pat, segs []string
	memo      []int8 // 0 unknown, 1 match, 2 no match
}

// match matches pat[p:] against segs[s:]. "**" takes zero or more segments;
// a trailing "**" takes one or more, so "build/**" leaves build walkable for
// "!build/keep.txt".
func (m *segMatcher) match(p, s int) bool {
	i := p*(len(m.segs)+1) + s
	if m.memo[i] != 0 {
		return m.memo[i] == 1
	}
	ok := m.compute(p, s)
	m.memo[i] = 2
	if ok {
		m.memo[i] = 1
	}
	return ok
}

func (m *segMatcher) compute(p, s int) bool {
	if p == len(m.pat) {
		return s == len(m.segs)
	}
	if m.pat[p] == "**" {
		first := s
		if p == len(m.pat)-1 {
			first = s + 1
		}
		for k := first; k <= len(m.segs); k++ {
			if m.match(p+1, k) {
				return true
			}
		}
		return false
	}
	return s < len(m.segs) && globSeg(m.pat[p], m.segs[s]) && m.match(p+1, s+1)
}

// globSeg matches one segment: "*" is zero or more characters, "?" one, "\x"
// a literal x. Characters are UTF-16 code units, as in JS.
func globSeg(patS, nameS string) bool {
	pat, name := utf16.Encode([]rune(patS)), utf16.Encode([]rune(nameS))
	p, n, star, mark := 0, 0, -1, 0
	for n < len(name) {
		switch {
		case p < len(pat) && pat[p] == '*':
			star, mark = p, n
			p++
		case p < len(pat) && pat[p] == '\\' && p+1 < len(pat) && pat[p+1] == name[n]:
			p += 2
			n++
		case p < len(pat) && pat[p] != '\\' && (pat[p] == '?' || pat[p] == name[n]):
			p++
			n++
		case star >= 0:
			p = star + 1
			mark++
			n = mark
		default:
			return false
		}
	}
	for p < len(pat) && pat[p] == '*' {
		p++
	}
	return p == len(pat)
}
