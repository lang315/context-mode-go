package security

import (
	"regexp"
	"strconv"
	"strings"
)

// maxUnwrap caps both the peels of one element and the depth of nested
// `bash -c` scripts (spec 8 §2, Q218).
const maxUnwrap = 32

var (
	assignRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	durationRe = regexp.MustCompile(`^\.?[0-9]`)
)

// wrapper describes one command wrapper's option syntax (spec 8 §2 table).
type wrapper struct {
	shorts     string   // short options that take a value
	longs      []string // long options that take a value
	skipAssign bool     // NAME=val words are skipped among the options
	refuse     string   // option chars that make this not a wrapper call
	duration   bool     // a duration word follows the options
	noOpts     bool     // compound prefix (`if`, `!`, `{`...): the next word is the command
}

var wrappers = map[string]wrapper{
	"sudo":    {shorts: "ugpChDrtUTR", longs: []string{"--user", "--group", "--prompt", "--chdir", "--host"}, skipAssign: true},
	"env":     {shorts: "uCSP", longs: []string{"--unset", "--chdir", "--split-string"}, skipAssign: true},
	"time":    {shorts: "fo", longs: []string{"--format", "--output"}},
	"nice":    {shorts: "n", longs: []string{"--adjustment"}},
	"timeout": {shorts: "sk", longs: []string{"--signal", "--kill-after"}, duration: true},
	"command": {refuse: "vV"},
	"xargs":   {shorts: "aEdILnPsJR", longs: []string{"--arg-file", "--delimiter", "--max-args", "--max-procs", "--max-chars"}},
	"nohup":   {}, "builtin": {}, "noglob": {},
	"exec":   {shorts: "a"},
	"stdbuf": {shorts: "ioe", longs: []string{"--input", "--output", "--error"}},
}

// Shell keywords and `{`/`!` put a command after them (Q226). The Bash route
// has no line fallback, so the element itself has to peel them.
func init() {
	for _, k := range []string{"!", "{", "if", "then", "elif", "else", "do", "while", "until"} {
		wrappers[k] = wrapper{noOpts: true}
	}
}

// elementsFor lists each element followed by its unwrapped forms, so a deny
// or ask rule sees `git push x` behind `sudo`, `env`, `timeout`, `bash -c`...
// The element comes first: a rule that matches it keeps reporting itself.
func elementsFor(els []string) []string {
	out := make([]string, 0, len(els))
	for _, el := range els {
		out = append(out, el)
		out = append(out, unwrapForms(el, 0)...)
		if strings.Contains(el, "$'") {
			// Added to the plain reading, never instead of it: a stray $' in
			// odd input must not move where a word ends.
			out = append(out, unwrap(el, 0, true)...)
		}
	}
	return out
}

type word struct {
	start int    // byte offset of the raw word in the element
	val   string // dequoted value
	end   int    // byte offset past the raw word
	ansi  bool   // holds a $'...' part
}

// shellWords splits el into words: whitespace separates outside quotes, '...'
// is literal, with ansi $'...' decodes its escapes, "..." honours \" and \\, outside quotes a backslash escapes the
// next byte, an unterminated quote runs to the end.
func shellWords(el string, ansi bool) []word {
	var ws []word
	for i := 0; i < len(el); {
		if isSpace(el[i]) {
			i++
			continue
		}
		if n := lineCont(el, i); n > 0 {
			i += n
			continue
		}
		w := word{start: i}
		var b strings.Builder
		for i < len(el) && !isSpace(el[i]) && lineCont(el, i) == 0 {
			switch c := el[i]; c {
			case '$':
				if !ansi || !strings.HasPrefix(el[i:], "$'") {
					b.WriteByte(c)
					i++
					break
				}
				i = ansiC(&b, el, i+2)
				w.ansi = true
			case '\'':
				i++
				for i < len(el) && el[i] != '\'' {
					b.WriteByte(el[i])
					i++
				}
				i++ // closing quote, or past the end
			case '"':
				i++
				for i < len(el) && el[i] != '"' {
					if el[i] == '\\' && i+1 < len(el) && (el[i+1] == '"' || el[i+1] == '\\') {
						i++
					}
					b.WriteByte(el[i])
					i++
				}
				i++
			case '\\':
				if i+1 < len(el) {
					i++
				}
				b.WriteByte(el[i])
				i++
			default:
				b.WriteByte(c)
				i++
			}
		}
		w.val, w.end = b.String(), min(i, len(el))
		ws = append(ws, w)
	}
	return ws
}

// ansiC writes the decoded body of a $'...' word that starts at el[i] and
// returns the offset past its closing quote. An escape strconv does not know
// stays as written.
func ansiC(b *strings.Builder, el string, i int) int {
	for i < len(el) && el[i] != '\'' {
		if el[i] == '\\' && i+1 < len(el) {
			if r, multibyte, tail, err := strconv.UnquoteChar(el[i:], '\''); err == nil {
				if multibyte {
					b.WriteRune(r)
				} else {
					b.WriteByte(byte(r))
				}
				i = len(el) - len(tail)
				continue
			}
			b.WriteByte(el[i])
			i++
		}
		b.WriteByte(el[i])
		i++
	}
	return i + 1
}

// lineCont is the length of a backslash-newline at el[i] (outside quotes it
// separates words), else 0.
func lineCont(el string, i int) int {
	switch {
	case strings.HasPrefix(el[i:], "\\\n"):
		return 2
	case strings.HasPrefix(el[i:], "\\\r\n"):
		return 3
	}
	return 0
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// unwrapForms returns the commands hidden behind the wrappers of el, in peel
// order (spec 8 §2). Forms keep the raw text as written.
func unwrapForms(el string, depth int) []string { return unwrap(el, depth, false) }

// unwrap is unwrapForms; with ansi, $'...' words are decoded.
func unwrap(el string, depth int, ansi bool) []string {
	ws := shellWords(el, ansi)
	var forms []string
	i := 0
	for peels := 0; ; {
		// A subshell's `(` before a word: strip it, here and after a compound prefix.
		parens := false
		for i < len(ws) && el[ws[i].start] == '(' {
			n := 0
			for ws[i].start+n < len(el) && el[ws[i].start+n] == '(' {
				n++
			}
			ws[i].start += n
			ws[i].val = strings.TrimLeft(ws[i].val, "(")
			parens = true
			if ws[i].val == "" {
				i++
			}
		}
		if parens && i < len(ws) {
			forms = append(forms, strings.TrimSpace(el[ws[i].start:]))
		}
		skipped := false
		for i < len(ws) && assignRe.MatchString(ws[i].val) {
			i++
			skipped = true
		}
		if i >= len(ws) {
			return forms
		}
		if skipped {
			forms = append(forms, strings.TrimSpace(el[ws[i].start:]))
		}
		if ws[i].ansi { // the decoded name, then the rest as written
			forms = append(forms, strings.TrimSpace(ws[i].val+el[ws[i].end:]))
		}
		name := asciiLower(ws[i].val)
		switch name {
		case "bash", "sh", "zsh", "ksh":
			return append(forms, shellScriptForms(ws[i+1:], depth, ansi)...)
		case "eval": // its words, joined, are a script
			var args []string
			for _, w := range ws[i+1:] {
				args = append(args, w.val)
			}
			return append(forms, scriptForms(strings.Join(args, " "), depth, ansi)...)
		}
		wr, ok := wrappers[name]
		if !ok {
			return forms
		}
		i++
		if !wr.noOpts {
			if i, ok = skipOptions(ws, i, wr); !ok {
				return forms
			}
		}
		if wr.duration {
			if i >= len(ws) || !durationRe.MatchString(ws[i].val) {
				return forms
			}
			i++
		}
		if i >= len(ws) {
			return forms
		}
		forms = append(forms, strings.TrimSpace(el[ws[i].start:]))
		if peels++; peels >= maxUnwrap {
			return forms
		}
	}
}

// skipOptions walks the wrapper's options from ws[i]; ok is false for a
// refused option (`command -v`).
func skipOptions(ws []word, i int, wr wrapper) (int, bool) {
	for i < len(ws) {
		w := ws[i].val
		switch {
		case w == "--":
			return i + 1, true
		case w == "-" || w == "" || (w[0] != '-' && !(wr.skipAssign && assignRe.MatchString(w))):
			return i, true
		case strings.HasPrefix(w, "--"):
			i++
			if !strings.Contains(w, "=") && contains(wr.longs, w) && i < len(ws) {
				i++
			}
		case w[0] == '-':
			cluster := w[1:]
			if strings.ContainsAny(cluster, wr.refuse) {
				return i, false
			}
			i++
			if k := strings.IndexAny(cluster, wr.shorts); k == len(cluster)-1 && i < len(ws) {
				i++
			}
		default: // NAME=val
			i++
		}
	}
	return i, true
}

// shellScriptForms handles `bash|sh|zsh|ksh [options] -c script`: the forms
// are those of the script. Without a c flag the first word is a script file, not unwrapped.
func shellScriptForms(ws []word, depth int, ansi bool) []string {
	hasC := false
	for i := 0; i < len(ws); i++ {
		w := ws[i].val
		switch {
		case w == "--rcfile" || w == "--init-file":
			i++
		case strings.HasPrefix(w, "--"):
		case w == "-o" || w == "+o" || w == "-O" || w == "+O":
			i++
		case len(w) > 0 && (w[0] == '-' || w[0] == '+'):
			if strings.Contains(w, "c") {
				hasC = true
			}
		default:
			if !hasC {
				return nil
			}
			return scriptForms(w, depth, ansi)
		}
	}
	return nil
}

// scriptForms is each element of a nested script followed by its own unwrapped
// forms.
func scriptForms(script string, depth int, ansi bool) []string {
	if depth >= maxUnwrap {
		return nil
	}
	var forms []string
	for _, e := range collectCommandElements(script) {
		forms = append(forms, e)
		forms = append(forms, unwrap(e, depth+1, ansi)...)
	}
	return forms
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
