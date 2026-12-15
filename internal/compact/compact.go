// Package compact builds the text cmgo-hook puts in place of a large Bash
// result in the main session or a subagent (bash-compact spec §1, §3,
// subagent-compact spec §1). No I/O.
package compact

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lang315/context-mode-go/internal/hookio"
)

const (
	DefaultMinBytes = 5120
	MaxBytes        = 30000 // Claude Code spills a larger Bash result to a file itself
	FullMarker      = "# cmgo:full"

	edgeBytes    = 1024
	maxMatches   = 20
	maxMatchLine = 200
)

// hasErrorWord reports whether line holds error, fail, panic or warn in any
// ASCII case: the lines the regexp (?i)error|fail|panic|warn matched, which a
// Go regexp took ~1 ms for on 20 KB. None of those letters has a non-ASCII
// simple fold (k and s do), so a byte scan is exact; TestHasErrorWord checks
// it against the regexp. b|0x20 lowers a letter and maps no other byte to one.
func hasErrorWord(line string) bool {
	for i := 0; i < len(line); i++ {
		var rest string
		switch line[i] | 0x20 {
		case 'e':
			rest = "rror"
		case 'f':
			rest = "ail"
		case 'p':
			rest = "anic"
		case 'w':
			rest = "arn"
		default:
			continue
		}
		if len(line)-i-1 >= len(rest) && foldEqual(line[i+1:i+1+len(rest)], rest) {
			return true
		}
	}
	return false
}

// foldEqual reports whether s is lower in ASCII letters of either case.
func foldEqual(s, lower string) bool {
	for i := 0; i < len(s); i++ {
		if s[i]|0x20 != lower[i] {
			return false
		}
	}
	return true
}

// MinBytes reads CMGO_BASH_COMPACT_MIN_BYTES: an integer 1-30000 is the
// threshold, 0 turns compaction off (returned as 0), anything else, unset
// included, is DefaultMinBytes.
func MinBytes(getenv func(string) string) int {
	n, err := strconv.Atoi(strings.TrimSpace(getenv("CMGO_BASH_COMPACT_MIN_BYTES")))
	if err != nil || n < 0 || n > MaxBytes {
		return DefaultMinBytes
	}
	return n
}

// Output is what the model sees of a Bash result: stdout, then stderr after
// a newline when both are non-empty.
func Output(stdout, stderr string) string {
	if stdout == "" || stderr == "" {
		return stdout + stderr
	}
	return stdout + "\n" + stderr
}

// intentMaxBytes is v2's ECHO_MAX_BYTES: a longer intent is not echoed.
const intentMaxBytes = 256

// HandleLine is v2's REPLACE_HANDLE_LINE (U:contracts/constants.ts:56-60) with
// no prefix and no asked words. An intent over intentMaxBytes becomes "...".
func HandleLine(intent, handle string, bytes int) string {
	if len(intent) > intentMaxBytes {
		intent = "..."
	}
	return "ctx_search({queries:[" + string(hookio.QuoteString(intent)) + "], source:" + string(hookio.QuoteString(handle)) +
		"}) (" + strconv.Itoa(bytes) + ` B); queries:[""] is in order.`
}

// Pointer is HandleLine plus cmgo's escape hatch (upstream surface spec §3.5).
func Pointer(intent, handle string, bytes int) string {
	return HandleLine(intent, handle, bytes) + ` Verbatim: re-run the command with "` + FullMarker + `" at the end.`
}

// labelIntentMax is the most bytes of intent a Bash source label keeps.
const labelIntentMax = 80

// Label is a Bash source's label, bash:<intent>#<tool_use_id> (PR 4 spec
// §7.1): the intent's first line, \r as a space, cut to labelIntentMax bytes
// at a UTF-8 boundary. The id keeps it unique.
func Label(intent, toolUseID string) string {
	intent, _, _ = strings.Cut(intent, "\n")
	intent = strings.ReplaceAll(intent, "\r", " ")
	if len(intent) > labelIntentMax {
		n := labelIntentMax
		for n > 0 && !utf8.RuneStart(intent[n]) {
			n--
		}
		intent = intent[:n]
	}
	return "bash:" + intent + "#" + toolUseID
}

// ReadLineMaxBytes is the longest line FileLine still sends to Read: Read
// refuses a call over 25,000 tokens and a token is at least one byte
// (subagent-compact spec §3, spike fact 5).
const ReadLineMaxBytes = 25000

// FileLine is the first pointer line, naming the file that holds the whole
// output (subagent-compact spec §3). stdoutOnly: the file is Claude Code's
// persisted stdout and stderr was not empty. content is the file's text.
func FileLine(path string, stdoutOnly bool, content string) string {
	head := "Full output: "
	if stdoutOnly {
		head = "Full stdout: "
	}
	how := " (Read it with offset and limit; they count lines.)"
	for rest := content; rest != ""; {
		line, after, _ := strings.Cut(rest, "\n")
		if len(line) > ReadLineMaxBytes {
			how = " (a line is too long for Read; use ctx_search.)"
			break
		}
		rest = after
	}
	return head + string(hookio.QuoteString(path)) + how
}

// Text returns what the model sees instead of output: the first and last
// edgeBytes cut at line boundaries, up to maxMatches lines of the middle that
// match error|fail|panic|warn, and the pointer line to the rest.
func Text(output, pointer string) string { return WithPointer(Body(output), pointer) }

// Body is Text without the pointer: the part that depends on output only. A
// caller that needs Text for several pointers builds Body once.
func Body(output string) string {
	head := cutHead(output, edgeBytes)
	tail := cutTail(output[len(head):], edgeBytes)
	middle := output[len(head) : len(output)-len(tail)]
	var matches []string
	for _, line := range strings.Split(middle, "\n") {
		if hasErrorWord(line) {
			matches = append(matches, line)
		}
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(head, "\n"))
	fmt.Fprintf(&b, "\n\n[cmgo: %.1f KB, %d lines; the middle is kept out of context.", float64(len(output))/1024, lineCount(output))
	switch n := len(matches); {
	case n == 0:
		b.WriteString("]\n")
	case n == 1:
		b.WriteString(" 1 line matches error|fail|panic|warn:]\n")
	case n <= maxMatches:
		fmt.Fprintf(&b, " %d lines match error|fail|panic|warn:]\n", n)
	default:
		fmt.Fprintf(&b, " %d lines match error|fail|panic|warn (first %d shown):]\n", n, maxMatches)
	}
	for _, m := range matches[:min(len(matches), maxMatches)] {
		b.WriteString(cutHead(m, maxMatchLine))
		b.WriteString("\n")
	}
	b.WriteString("...\n")
	b.WriteString(strings.TrimRight(tail, "\n"))
	return b.String()
}

// WithPointer is Text of the output Body was built from.
func WithPointer(body, pointer string) string { return body + "\n\n" + pointer }

// cutHead returns at most the first n bytes of s, cut back to the last
// newline when there is one, else to a UTF-8 boundary.
func cutHead(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if i := strings.LastIndexByte(s[:n], '\n'); i >= 0 {
		return s[:i+1]
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// cutTail returns at most the last n bytes of s, cut forward to just after
// the first newline when there is one, else to a UTF-8 boundary.
func cutTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	start := len(s) - n
	if i := strings.IndexByte(s[start:], '\n'); i >= 0 && start+i+1 < len(s) {
		return s[start+i+1:]
	}
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// lineCount counts the lines of s; a trailing newline does not start one.
func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimRight(s, "\n"), "\n") + 1
}
