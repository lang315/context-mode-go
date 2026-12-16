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
