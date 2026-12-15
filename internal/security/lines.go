package security

import "strings"

// lineSegments is the fallback for code that collectCommandElements cannot
// split: a bare apostrophe in a comment or heredoc opens a quote that runs to
// the end of the code, and if/for/then/do/{ }/( ) put a command after a
// keyword or bracket. It splits on newlines and on the shell's separators
// (; & | ( ) { } and backtick) outside quotes, drops leading keywords and
// comments, and collapses whitespace so "git  push" and "git\tpush" match.
// It tracks ' and " quotes within one line and resets the quote state at every
// \n and \r. Known limits (spec 7b §2, Q207): a stray quote earlier on the same
// line still hides a command after it (echo don't; git push); a quoted string
// spanning lines has its later lines checked as commands (over-match,
// accepted).
func lineSegments(code string) []string {
	var pieces []string
	var cur strings.Builder
	var quote rune // quote state resets at every line, so a stray ' only spoils its own line
	flush := func() { pieces = append(pieces, cur.String()); cur.Reset() }
	for _, r := range code {
		switch {
		case r == '\n' || r == '\r':
			flush()
			quote = 0
		case quote != 0:
			if r == quote {
				quote = 0
			}
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote = r
			cur.WriteRune(r)
		case strings.ContainsRune(";&|(){}`", r):
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	var out []string
	for _, p := range pieces {
		f := strings.Fields(p)
		for len(f) > 0 && isLeadKeyword(f[0]) {
			f = f[1:]
		}
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		out = append(out, strings.Join(f, " "))
	}
	return out
}

func isLeadKeyword(w string) bool {
	switch w {
	case "then", "do", "else", "elif", "!":
		return true
	}
	return false
}
