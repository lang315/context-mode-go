package security

import "testing"

func TestLineFallbackAsk(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), `{"permissions":{"ask":["Bash(git push *)"]}}`)
	for _, c := range []string{
		"# don't\ngit push x",
		"if true; then git push x; fi",
		"for i in 1; do git push x; done",
		"(git push x)",
		"{ git push x; }",
		"! git push x",
		"git\tpush x",
		"git  push x",
		"echo don't\r\ngit push x",
		"cat <<E\nit's\nE\ngit push x",
		"if git push x; then :; fi",
		"while git push x; do :; done",
		"until git push x; do :; done",
		"git \\\npush x",
		"git \\\r\npush x",
		"echo a#b; git push x",
	} {
		if got := p.AskCommand(c); got != "Bash(git push *)" {
			t.Errorf("AskCommand(%q) = %q, want Bash(git push *)", c, got)
		}
	}
	if got := p.AskCommand("echo 'git push x'"); got != "" {
		t.Errorf("AskCommand(quoted) = %q, want none", got)
	}
}

func TestLineFallbackDeny(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Bash(sudo *)"]}}`)
	const code = "# don't\nsudo ls"
	if blocked, pat := p.CheckCommand(code); !blocked || pat != "Bash(sudo *)" {
		t.Errorf("CheckCommand = %v, %q", blocked, pat)
	}
	if blocked, _, pat := p.CheckCodeMatch("shell", code); !blocked || pat != "Bash(sudo *)" {
		t.Errorf("CheckCodeMatch = %v, %q", blocked, pat)
	}
	// The Bash route is unchanged: the same value as on the base commit.
	if d, pat := p.EvaluateCommand(code); d != "ask" || pat != "" {
		t.Errorf("EvaluateCommand = %q, %q, want ask with no pattern", d, pat)
	}
	if blocked, _ := p.CheckCommand(`echo "a; sudo ls"`); blocked {
		t.Error("a quoted ; blocked: the fallback must not split inside quotes on one line")
	}
}

func TestLineFallbackLimits(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), `{"permissions":{"ask":["Bash(git push *)"],"deny":["Bash(sudo *)"]}}`)
	// known limit (spec 7b §2, Q207): a stray quote earlier on the line hides the command.
	if got := p.AskCommand("echo don't; git push x"); got != "" {
		t.Errorf("AskCommand = %q, want none", got)
	}
	// known limit (ask spec §2): the { of ${#x} splits the line and the # then starts a comment, so the rest is
	// dropped. The leading # don't makes the main splitter miss, so the fallback decides; the control matches.
	if got := p.AskCommand("# don't\necho x; git push x"); got == "" {
		t.Error("control: AskCommand found no match")
	}
	if got := p.AskCommand("# don't\necho ${#x}; git push x"); got != "" {
		t.Errorf("AskCommand = %q, want none", got)
	}
	// known limit (spec 7b §2, Q207): the later line of a multi-line quoted string is checked as a command.
	if blocked, _ := p.CheckCommand("echo 'x\nsudo ls'"); !blocked {
		t.Error("multi-line quoted string not over-matched")
	}
}

func TestLineFallbackComments(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), `{"permissions":{"ask":["Bash(git push *)"]}}`)
	for _, c := range []string{"# (git push x)", "echo hi # (git push x)", "echo hi\n# git push x"} {
		if got := p.AskCommand(c); got != "" {
			t.Errorf("AskCommand(%q) = %q, want none", c, got)
		}
	}
}
