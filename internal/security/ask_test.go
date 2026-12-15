package security

import (
	"runtime"
	"testing"
)

const askSettings = `{"permissions":{"ask":["Bash(git push *)","Bash(gh pr merge:*)"],"deny":["Bash(sudo *)"]}}`

func TestAskCommand(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), askSettings)

	cases := []struct{ cmd, want string }{
		{"git push origin main", "Bash(git push *)"},
		{"git push", "Bash(git push *)"},
		{"echo ok && git push", "Bash(git push *)"},
		{"echo $(gh pr merge 5)", "Bash(gh pr merge:*)"},
		{"git pull", ""},
		{"sudo ls", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := p.AskCommand(c.cmd); got != c.want {
			t.Errorf("AskCommand(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}

func TestAskCommandDarwinCaseFolding(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("case folding applies on darwin only")
	}
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), askSettings)
	if got := p.AskCommand("GIT PUSH x"); got != "Bash(git push *)" {
		t.Errorf("AskCommand(GIT PUSH x) = %q", got)
	}
}

func TestAskCommandFileOrder(t *testing.T) {
	p, project, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), askSettings)
	if got := p.AskCommand("git push x"); got != "Bash(git push *)" {
		t.Errorf("AskCommand = %q, want the user-settings rule", got)
	}
	// Both files match with different patterns: the project file wins.
	writeFile(t, sharedSettings(project), `{"permissions":{"ask":["Bash(git *)"]}}`)
	if got := p.AskCommand("git push x"); got != "Bash(git *)" {
		t.Errorf("AskCommand = %q, want the project rule", got)
	}
}

// Elements loop outer, files inner (as matchCommand does): element a is
// checked against every file before element b.
func TestAskCommandElementsOuter(t *testing.T) {
	p, project, home, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), `{"permissions":{"ask":["Bash(b)"]}}`)
	writeFile(t, homeSettings(home), `{"permissions":{"ask":["Bash(a)"]}}`)
	if got := p.AskCommand("a && b"); got != "Bash(a)" {
		t.Errorf("AskCommand = %q, want Bash(a)", got)
	}
}

func TestAskCommandIgnoresAllow(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, localSettings(project), `{"permissions":{"allow":["Bash(git push *)"]}}`)
	writeFile(t, sharedSettings(project), askSettings)
	if got := p.AskCommand("git push x"); got != "Bash(git push *)" {
		t.Errorf("AskCommand = %q, want the ask rule despite an earlier allow", got)
	}
}

func TestAskCode(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), askSettings)

	cases := []struct{ lang, code, want string }{
		{"shell", "git push", "Bash(git push *)"},
		{"python", "import subprocess\nsubprocess.run(\"git push\", shell=True)", "Bash(git push *)"},
		{"python", "print('git push')", ""},
		{"javascript", "require('child_process').execSync('git push')", "Bash(git push *)"},
	}
	for _, c := range cases {
		if got := p.AskCode(c.lang, c.code); got != c.want {
			t.Errorf("AskCode(%q, %q) = %q, want %q", c.lang, c.code, got, c.want)
		}
	}
}

func TestAskNilPolicy(t *testing.T) {
	var p *Policy
	if got := p.AskCommand("git push"); got != "" {
		t.Errorf("AskCommand on nil = %q", got)
	}
	if got := p.AskCode("shell", "git push"); got != "" {
		t.Errorf("AskCode on nil = %q", got)
	}
}

// Rows of spec 8 §3. The settings hold no rule that matches a wrapper itself,
// so a hit proves the unwrapped form matched.
func TestAskUnwrap(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	writeFile(t, sharedSettings(project), `{"permissions":{"ask":["Bash(git push *)","Bash(env *)"]}}`)
	const gp = "Bash(git push *)"
	cases := []struct{ cmd, want string }{
		{"sudo git push x", gp},
		{"sudo -u bob -E git push x", gp},
		{"FOO=1 git push x", gp},
		{"timeout -s KILL 2.5m git push x", gp},
		{"timeout 5 git push x", gp},
		{"timeout git push x", ""},
		{"nice -n 10 git push x", gp},
		{"nohup git push x", gp},
		{"stdbuf -oL git push x", gp},
		{"command git push x", gp},
		{"builtin git push x", gp},
		{"noglob git push x", gp},
		{"time -p git push x", gp},
		{"command -v git", ""},
		{"echo a | xargs -n 1 git push x", gp},
		{"bash -c 'git push x'", gp},
		{`sh -c "git push x"`, gp},
		{"zsh -lc 'git push x'", gp},
		{`bash -o pipefail -c "a | git push x"`, gp},
		{"bash script.sh", ""},
		{"SUDO git push x", gp},
		{"/usr/bin/sudo git push x", ""},
		{"sudo /usr/bin/git push x", ""},
		{"sudo", ""},
		{"sudo ls", ""},
		{"bash -c 'sudo X=1 git push x'", gp},
		{"sudo FOO=1 git push x", gp},
		{"echo ok; sudo git push x", gp},
		{"X='a\nb' sudo git push x", gp}, // only the element pass sees this one
		{"echo $(sudo git push x)", gp},
		// The intermediate form matches too: Bash(env *) sees sudo env ...
		{"sudo env FOO=1 ls", "Bash(env *)"},
		// Line fallback pass: the apostrophe hides the command from the element pass.
		{"# don't\nsudo git push x", gp},
	}
	for _, c := range cases {
		if got := p.AskCommand(c.cmd); got != c.want {
			t.Errorf("AskCommand(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
	if got := p.AskCode("python", "import subprocess\nsubprocess.run('sudo git push x', shell=True)"); got != gp {
		t.Errorf("AskCode python = %q, want %q", got, gp)
	}
	if got := p.AskCode("shell", "timeout 5 git push x"); got != gp {
		t.Errorf("AskCode shell = %q, want %q", got, gp)
	}
}
