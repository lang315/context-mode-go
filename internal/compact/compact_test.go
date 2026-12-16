package compact

import (
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// numbered is n lines of test-runner output; extra replaces line i.
func numbered(n int, extra map[int]string) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		if s, ok := extra[i]; ok {
			b.WriteString(s + "\n")
			continue
		}
		fmt.Fprintf(&b, "line %04d ok github.com/x/pkg%d 0.01s\n", i, i)
	}
	return b.String()
}

func TestTextHeadTailAndFooter(t *testing.T) {
	out := numbered(500, nil)
	got := Text(out, "POINTER")
	head, _, ok := strings.Cut(got, "\n\n[cmgo:")
	if !ok || !strings.HasPrefix(got, "line 0000 ") || len(head) > 1024 {
		t.Fatalf("head (%d bytes):\n%s", len(head), got)
	}
	for _, want := range []string{
		fmt.Sprintf("[cmgo: %.1f KB, 500 lines; the middle is kept out of context.]\n...\n", float64(len(out))/1024),
		"line 0499 ok",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "line 0250 ") {
		t.Errorf("middle line shown:\n%s", got)
	}
	if !strings.HasSuffix(got, "line 0499 ok github.com/x/pkg499 0.01s\n\nPOINTER") {
		t.Errorf("does not end with the pointer:\n%s", got)
	}
}

func TestHandleLineGolden(t *testing.T) {
	// v2-search.json h-line: REPLACE_HANDLE_LINE("ls -la", "s5", 17006).
	if got := HandleLine("ls -la", "s5", 17006); got != `ctx_search({queries:["ls -la"], source:"s5"}) (17006 B); queries:[""] is in order.` {
		t.Fatalf("%q", got)
	}
}

func TestHandleLineLongIntent(t *testing.T) {
	if got := HandleLine(strings.Repeat("q", 300), "s5", 9); got != `ctx_search({queries:["..."], source:"s5"}) (9 B); queries:[""] is in order.` {
		t.Fatalf("%q", got)
	}
	if got := Pointer("ls", "s5", 9); got != `ctx_search({queries:["ls"], source:"s5"}) (9 B); queries:[""] is in order. Verbatim: re-run the command with "# cmgo:full" at the end.` {
		t.Fatalf("pointer %q", got)
	}
}

func TestTextEndsWithPointer(t *testing.T) {
	got := Text(numbered(500, nil), "P")
	if !strings.HasSuffix(got, "\n\nP") || strings.Contains(got, "is indexed as") {
		t.Fatalf("%q", got[max(0, len(got)-200):])
	}
}

func TestTextMatches(t *testing.T) {
	out := numbered(500, map[int]string{3: "error in head", 250: "--- FAIL: TestX (0.00s)", 260: "panic: boom"})
	got := Text(out, "bash:t1")
	if !strings.Contains(got, " 2 lines match error|fail|panic|warn:]\n--- FAIL: TestX (0.00s)\npanic: boom\n...\n") {
		t.Errorf("matches:\n%s", got)
	}
	if n := strings.Count(got, "error in head"); n != 1 {
		t.Errorf("head match shown %d times, want 1 (head only)", n)
	}
	one := Text(numbered(500, map[int]string{250: "WARNING: x"}), "bash:t1")
	if !strings.Contains(one, " 1 line matches error|fail|panic|warn:]\nWARNING: x\n") {
		t.Errorf("one match:\n%s", one)
	}
}

func TestTextManyMatchesAndLongLine(t *testing.T) {
	extra := map[int]string{}
	for i := 200; i <= 220; i++ {
		extra[i] = fmt.Sprintf("warn %d", i)
	}
	got := Text(numbered(500, extra), "bash:t1")
	if !strings.Contains(got, " 21 lines match error|fail|panic|warn (first 20 shown):]\n") ||
		!strings.Contains(got, "warn 219\n") || strings.Contains(got, "warn 220") {
		t.Errorf("21 matches:\n%s", got)
	}
	long := Text(numbered(500, map[int]string{250: "error " + strings.Repeat("x", 500)}), "bash:t1")
	if !strings.Contains(long, "error "+strings.Repeat("x", 194)+"\n") || strings.Contains(long, strings.Repeat("x", 195)) {
		t.Errorf("long match not cut to 200 bytes:\n%s", long)
	}
}

func TestTextNoNewlineStaysUTF8(t *testing.T) {
	got := Text(strings.Repeat("é", 10000), "bash:t1") // 20,000 bytes, no newline
	if !utf8.ValidString(got) || len(got) > 4096 {
		t.Fatalf("valid %v, %d bytes", utf8.ValidString(got), len(got))
	}
}

func TestMinBytes(t *testing.T) {
	for v, want := range map[string]int{"": 5120, "0": 0, "junk": 5120, "-1": 5120, "1": 1, "30000": 30000, "30001": 5120, " 8192 ": 8192} {
		if got := MinBytes(func(string) string { return v }); got != want {
			t.Errorf("MinBytes(%q) = %d, want %d", v, got, want)
		}
	}
}

func TestOutput(t *testing.T) {
	for _, c := range [][3]string{{"a", "", "a"}, {"", "b", "b"}, {"a", "b", "a\nb"}, {"", "", ""}} {
		if got := Output(c[0], c[1]); got != c[2] {
			t.Errorf("Output(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// PR 4 spec §7.1: bash:<intent>#<tool_use_id>, the intent's first line with
// \r as a space, cut to 80 bytes at a UTF-8 boundary.
func TestLabel(t *testing.T) {
	cases := []struct{ intent, want string }{
		{"Run tests", "bash:Run tests#tu1"},
		{"first line\nsecond", "bash:first line#tu1"},
		{"a\rb", "bash:a b#tu1"},
		{strings.Repeat("a", 79) + "é", "bash:" + strings.Repeat("a", 79) + "#tu1"},
		{strings.Repeat("b", 80), "bash:" + strings.Repeat("b", 80) + "#tu1"},
	}
	for _, c := range cases {
		if got := Label(c.intent, "tu1"); got != c.want {
			t.Errorf("Label(%q) = %q, want %q", c.intent, got, c.want)
		}
	}
}

func TestFileLine(t *testing.T) {
	const ok = ` (Read it with offset and limit; they count lines.)`
	const long = ` (a line is too long for Read; use ctx_search.)`
	for _, c := range []struct {
		path       string
		stdoutOnly bool
		content    string
		want       string
	}{
		{"/a/b.txt", false, "x\n", `Full output: "/a/b.txt"` + ok},
		{"/a/b.txt", true, "x\n", `Full stdout: "/a/b.txt"` + ok},
		{"/a/b.txt", false, strings.Repeat("a", 25000) + "\n", `Full output: "/a/b.txt"` + ok},
		{"/a/b.txt", false, strings.Repeat("a", 25000), `Full output: "/a/b.txt"` + ok},
		{"/a/b.txt", false, "x\n" + strings.Repeat("a", 25001), `Full output: "/a/b.txt"` + long},
		{"/a/b.txt", false, strings.Repeat("a", 25001) + "\nx", `Full output: "/a/b.txt"` + long},
		{`/a/"q".txt`, false, "x", `Full output: "/a/\"q\".txt"` + ok},
	} {
		if got := FileLine(c.path, c.stdoutOnly, c.content); got != c.want {
			t.Errorf("FileLine(%q, %v, %d B) = %q, want %q", c.path, c.stdoutOnly, len(c.content), got, c.want)
		}
	}
}

func TestTextIsBodyWithPointer(t *testing.T) {
	out := numbered(500, map[int]string{250: "error: boom"})
	for _, p := range []string{"P", "ptr\nline two"} {
		if got, want := Text(out, p), WithPointer(Body(out), p); got != want {
			t.Errorf("Text(%q) = %q, want %q", p, got, want)
		}
	}
	if got := Text(out, "P"); !strings.HasSuffix(got, "\n\nP") {
		t.Errorf("Text does not end with the pointer after a blank line: %q", got[len(got)-20:])
	}
}

var oldMatchRE = regexp.MustCompile(`(?i)error|fail|panic|warn`)

// The scan must match exactly what the old (?i) regexp matched.
func TestHasErrorWord(t *testing.T) {
	check := func(line string) {
		t.Helper()
		if got, want := hasErrorWord(line), oldMatchRE.MatchString(line); got != want {
			t.Errorf("hasErrorWord(%q) = %v, regexp says %v", line, got, want)
		}
	}
	// Every rune that folds, put in each position of each word.
	words := []string{"error", "fail", "panic", "warn"}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if unicode.SimpleFold(r) == r && r > 0x7f {
			continue // no fold: cannot differ from the ASCII cases below
		}
		for _, w := range words {
			for i := range w {
				check(w[:i] + string(r) + w[i+1:])
			}
		}
	}
	// Named cases: ſ (U+017F) folds to s, K (U+212A) to k, neither is in a pattern.
	for _, l := range []string{"", "ERROR", "Error", "eRrOr", "FAIL", "failed", "Panic", "WARN", "warning", "erro", "err or", "erroſ",
		"Kerror", "faſ", "ſ", "K", "wārn", "é", "pan\xffic", "xxerrorxx", "no match here", "e", "w", "ewarn", "FAIl"} {
		check(l)
	}
	// Random lines from a fixed seed.
	frag := []string{"error", "fail", "panic", "warn", "ERR", "Fa", "il", "pan", "ic", "wa", "rn", "e", "r", "o", " ", "x", "7", "-", "ſ", "K", "é", "İ", "ı", "\xff", "\t", "ok", "FAIL", "Warn"}
	rng := rand.New(rand.NewSource(1))
	for n := 0; n < 200000; n++ {
		var b strings.Builder
		for k := rng.Intn(8) + 1; k > 0; k-- {
			b.WriteString(frag[rng.Intn(len(frag))])
		}
		check(b.String())
	}
}
