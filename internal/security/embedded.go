package security

import (
	"regexp"
	"strings"
	"sync"
)

// Quote alternations replace the JS backreference form (['"])(.*?)\1, which
// RE2 lacks. Leftmost-first submatching makes the lazy bodies equivalent.
// The s flag lets a quoted command span lines (spec §2, C3).
const (
	q2 = `(?s:'(.*?)'|"(.*?)")`
	q3 = `(?s:'(.*?)'|"(.*?)"|` + "`(.*?)`" + `)`
)

// shellEscapePatterns ports SHELL_ESCAPE_PATTERNS (security.ts:795-825).
var shellEscapePatterns = sync.OnceValue(func() map[string][]*regexp.Regexp {
	jsShellEscapes := []*regexp.Regexp{
		regexp.MustCompile(`exec(?:Sync|File|FileSync)?\(\s*` + q3),
		regexp.MustCompile(`spawn(?:Sync)?\(\s*` + q3),
	}
	return map[string][]*regexp.Regexp{
		"python": {
			regexp.MustCompile(`os\.system\(\s*` + q2 + `\s*\)`),
			regexp.MustCompile(`subprocess\.(?:run|call|Popen|check_output|check_call)\(\s*` + q2),
		},
		"javascript": jsShellEscapes,
		"typescript": jsShellEscapes,
		"ruby": {
			regexp.MustCompile(`system\(\s*` + q2),
			regexp.MustCompile("`(.*?)`"),
			// Also a backtick command that spans lines. The one-line regex above stays, so a stray
			// backtick on an earlier line cannot hide a later one-line command. Branch 1 (no capture)
			// eats a one-line pair so the next pair is not matched against its closing backtick;
			// branch 2 captures a span that holds a newline. shortcut: a stray unpaired backtick
			// before a multi-line command pairs with its opening backtick and hides it. The same
			// stray backtick also makes branch 2 capture the Ruby code up to the next backtick, so a
			// line like rm = 1 after "# it`s" is checked as a command and can be denied or asked
			// (fail closed; pinned in TestEmbeddedRubyStrayBacktickFalsePositive). Upgrade with a
			// real Ruby lexer.
			regexp.MustCompile("`[^`\n]*`|`([^`]*\n[^`]*)`"),
		},
		"go": {
			regexp.MustCompile(`exec\.Command\(\s*` + q3),
		},
		"php": {
			regexp.MustCompile(`shell_exec\(\s*` + q3),
			regexp.MustCompile(`(?:^|[^.])exec\(\s*` + q3),
			regexp.MustCompile(`(?:^|[^.])system\(\s*` + q3),
			regexp.MustCompile(`passthru\(\s*` + q3),
			regexp.MustCompile(`proc_open\(\s*` + q3),
		},
		"rust": {
			regexp.MustCompile(`Command::new\(\s*` + q3),
		},
	}
})

var (
	pySubprocessList = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`subprocess\.(?:run|call|Popen|check_output|check_call)\(\s*\[([^\]]+)\]`)
	})
	quotedString = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(q2) })
	anyQuoted    = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(q3) })
)

// argvCalls matches a call and its leading string arguments, the list bracket
// of exec("git", ["push"]) and Go's context argument included.
var argvCalls = sync.OnceValue(func() map[string]*regexp.Regexp {
	const str = `(?:'[^'\n]*'|"[^"\n]*"|` + "`[^`\n]*`" + `)`
	const list = `(` + str + `(?:\s*,\s*\[?\s*` + str + `)*)`
	const args = `\(\s*` + list
	js := regexp.MustCompile(`(?:exec(?:Sync|File|FileSync)?|spawn(?:Sync)?)` + args)
	return map[string]*regexp.Regexp{
		"javascript": js,
		"typescript": js,
		"ruby":       regexp.MustCompile(`system` + args),
		"go":         regexp.MustCompile(`exec\.Command(?:\(\s*|Context\(\s*(?:[^,()\n]|\([^()\n]*\))+,\s*)` + list),
		// The ported join of a Python list is unquoted; this one is added to it.
		"python": regexp.MustCompile(`subprocess\.(?:run|call|Popen|check_output|check_call)\(\s*\[\s*` + list),
	}
})

// embeddedCommands is every shell command found in code: the ported ones, then
// each argument list as a shell line, one word per argument.
func embeddedCommands(code, language string) []string {
	cmds := extractShellCommands(code, language)
	re := argvCalls()[language]
	if re == nil {
		return cmds
	}
	for _, m := range re.FindAllStringSubmatch(code, -1) {
		var args []string
		for _, a := range anyQuoted().FindAllStringSubmatch(m[1], -1) {
			args = append(args, shellQuote(firstGroup(a)))
		}
		if len(args) > 1 { // one string is a command line, checked above
			cmds = append(cmds, strings.Join(args, " "))
		}
	}
	return cmds
}

var plainWord = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`) })

// shellQuote writes arg as one shell word, so a separator in it splits nothing
// and `sh -c` still hands its script to the unwrapper.
func shellQuote(arg string) string {
	switch {
	case plainWord().MatchString(arg):
		return arg
	case !strings.Contains(arg, "'"):
		return "'" + arg + "'"
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`").Replace(arg) + `"`
}

// firstGroup returns the first non-empty capture group (the command body).
func firstGroup(m []string) string {
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

// extractShellCommands ports security.ts:858-889 (with the Python list form,
// security.ts:834-849): subprocess.run(["rm", "-rf", "/"]) gives "rm -rf /".
func extractShellCommands(code, language string) []string {
	var cmds []string
	for _, re := range shellEscapePatterns()[language] {
		for _, m := range re.FindAllStringSubmatch(code, -1) {
			if c := firstGroup(m); c != "" {
				cmds = append(cmds, c)
			}
		}
	}
	if language == "python" {
		for _, m := range pySubprocessList().FindAllStringSubmatch(code, -1) {
			var args []string
			for _, a := range quotedString().FindAllStringSubmatch(m[1], -1) {
				args = append(args, a[1]+a[2])
			}
			if len(args) > 0 {
				cmds = append(cmds, strings.Join(args, " "))
			}
		}
	}
	return cmds
}

// EmbeddedBlockedMessage is the TS deny text for a shell command found inside
// non-shell code (server.ts:1151).
func EmbeddedBlockedMessage(cmd, pattern string) string {
	return `Command blocked by security policy: embedded shell command "` + cmd + `" matches deny pattern ` + pattern
}

// CheckCode ports the language dispatch at server.ts:1745-1750: shell code is
// checked as a command; other languages are scanned for embedded commands.
// Use CheckCodeMatch when the message must name the embedded command.
func (p *Policy) CheckCode(language, code string) (blocked bool, pattern string) {
	blocked, _, pattern = p.CheckCodeMatch(language, code)
	return blocked, pattern
}

// CheckCodeMatch is CheckCode that also returns the embedded command that
// matched ("" for shell). Callers build the text with BlockedMessage when cmd
// is "" and EmbeddedBlockedMessage otherwise (checkNonShellDenyPolicy,
// server.ts:1137-1162).
func (p *Policy) CheckCodeMatch(language, code string) (blocked bool, cmd, pattern string) {
	if language == "shell" {
		blocked, pattern = p.CheckCommand(code)
		return blocked, "", pattern
	}
	cmds := embeddedCommands(code, language)
	if len(cmds) == 0 {
		return false, "", ""
	}
	rules := p.rules() // one stat per settings file per call
	for _, c := range cmds {
		if blocked, pattern = matchCommandLines(rules, c); blocked {
			return true, c, pattern
		}
	}
	return false, "", ""
}
