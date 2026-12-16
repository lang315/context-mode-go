package security

import "strings"

// lineSegments is the fallback for code that collectCommandElements cannot
// split: a bare apostrophe in a comment or heredoc opens a quote that runs to
// the end of the code, and if/while/for/then/do/{ }/( ) put a command after a
// keyword or bracket. It splits on newlines and on the shell's separators
// (; & | ( ) { } and backtick) outside quotes, drops leading keywords, and
// collapses whitespace so "git  push" and "git\tpush" match. Outside quotes a
// backslash before a newline (or CRLF) joins the lines as a space, and a #
// that starts a word drops the rest of its line (a#b stays).
// It tracks ' and " quotes within one line and resets the quote state at every
// \n and \r. Known limits (spec 7b §2, Q207): a stray quote earlier on the same
// line still hides a command after it (echo don't; git push); the { of ${#x}
// splits the line and the # then drops the rest of it (echo ${#x}; git push
// is missed); a quoted string spanning lines has its later lines checked as
// commands (over-match, accepted).
func lineSegments(code string) []string {
	var pieces []string
	var cur strings.Builder
	var quote rune // quote state resets at every line, so a stray ' only spoils its own line
	flush := func() { pieces = append(pieces, cur.String()); cur.Reset() }
	rs := []rune(code)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\n' || r == '\r':
			flush()
			quote = 0
		case quote != 0:
			if r == quote {
				quote = 0
			}
			cur.WriteRune(r)
		case r == '\\' && i+1 < len(rs) && (rs[i+1] == '\n' || rs[i+1] == '\r'):
			i++
			if rs[i] == '\r' && i+1 < len(rs) && rs[i+1] == '\n' {
				i++
			}
			cur.WriteByte(' ')
		case r == '#' && wordStart(cur.String()):
			for i+1 < len(rs) && rs[i+1] != '\n' && rs[i+1] != '\r' {
				i++
			}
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
		if len(f) > 0 {
			out = append(out, strings.Join(f, " "))
		}
	}
	return out
}

// wordStart reports whether a rune appended to piece starts a word.
func wordStart(piece string) bool {
	return piece == "" || strings.HasSuffix(piece, " ") || strings.HasSuffix(piece, "\t")
}

func isLeadKeyword(w string) bool {
	switch w {
	case "if", "while", "until", "then", "do", "else", "elif", "!":
		return true
	}
	return false
}
