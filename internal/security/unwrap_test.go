package security

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestUnwrapForms(t *testing.T) {
	gp := "git push x"
	cases := []struct {
		in   string
		want []string
	}{
		{"sudo git push x", []string{gp}},
		{"sudo -u bob -E git push x", []string{gp}},
		{"sudo env FOO=1 git push x", []string{"env FOO=1 git push x", gp}},
		{"env -i -u HOME A=1 B=2 git push x", []string{gp}},
		{"FOO=1 git push x", []string{gp}},
		{"FOO=1 BAR+=2 git push x", []string{gp}},
		{"FOO=1", nil},
		{"timeout -s KILL 2.5m git push x", []string{gp}},
		{"timeout 5 git push x", []string{gp}},
		{"timeout git push x", nil},
		{"nice -n 10 git push x", []string{gp}},
		{"nohup git push x", []string{gp}},
		{"stdbuf -oL git push x", []string{gp}},
		{"stdbuf -o L git push x", []string{gp}},
		{"command git push x", []string{gp}},
		{"builtin git push x", []string{gp}},
		{"noglob git push x", []string{gp}},
		{"time -p git push x", []string{gp}},
		{"command -v git", nil},
		{"command -V git", nil},
		{"xargs -n 1 git push x", []string{gp}},
		{"xargs --max-args 1 git push x", []string{gp}},
		{"xargs --max-args=1 git push x", []string{gp}},
		{"sudo -- git push x", []string{gp}},
		{"bash -c 'git push x'", []string{gp}},
		{`sh -c "git push x"`, []string{gp}},
		{"zsh -lc 'git push x'", []string{gp}},
		{`bash -o pipefail -c "a | git push x"`, []string{"a", gp}},
		{"bash -c 'sudo env X=1 git push x'", []string{"sudo env X=1 git push x", "env X=1 git push x", gp}},
		{"bash script.sh", nil},
		{"bash -c 'git push x", []string{gp}},
		{"SUDO git push x", []string{gp}},
		{"/usr/bin/sudo git push x", nil},
		{"sudo /usr/bin/git push x", []string{"/usr/bin/git push x"}},
		{"sudo", nil},
		{"env", nil},
		{"env - git push x", []string{"- git push x"}},
		{"env -S 'git push x'", nil},
		{"timeout .5 rm -rf /x", []string{"rm -rf /x"}},
		{"timeout 1e3 rm -rf /x", []string{"rm -rf /x"}},
		{"timeout 0x5 git push x", []string{gp}},
		{"env -P /usr/bin git push x", []string{gp}},
		{"xargs -J % git push %", []string{"git push %"}},
		{"xargs -I % -R 1 git push %", []string{"git push %"}},
		{"bash --rcfile /dev/null -c 'git push x'", []string{gp}},
		{"bash --init-file f -c 'git push x'", []string{gp}},
		{"(sudo rm -rf /x)", []string{"sudo rm -rf /x)", "rm -rf /x)"}},
		{"( sudo rm -rf /x)", []string{"sudo rm -rf /x)", "rm -rf /x)"}},
		{"((sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"{ sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"! sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"if sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"IF sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"then sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"elif sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"else sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"do sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"while sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"until sudo rm -rf /x", []string{"sudo rm -rf /x", "rm -rf /x"}},
		{"! (sudo rm -rf /x)", []string{"(sudo rm -rf /x)", "sudo rm -rf /x)", "rm -rf /x)"}},
		{"if (sudo rm -rf /x)", []string{"(sudo rm -rf /x)", "sudo rm -rf /x)", "rm -rf /x)"}},
		{"! ( ( sudo rm -rf /x", []string{"( ( sudo rm -rf /x", "sudo rm -rf /x", "rm -rf /x"}},
		{"if", nil},
		{"(", nil},
		{"sudo \\\nrm -rf /x", []string{"rm -rf /x"}},
		{"sudo \\\r\nrm -rf /x", []string{"rm -rf /x"}},
		{"ls -la", nil},
		{"", nil},
	}
	for _, c := range cases {
		if got := unwrapForms(c.in, 0); !reflect.DeepEqual(got, c.want) {
			t.Errorf("unwrapForms(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestUnwrapTerminates(t *testing.T) {
	got := unwrapForms(strings.Repeat("sudo ", 200)+"git push x", 0)
	if len(got) != 32 {
		t.Errorf("200 sudo: %d forms, want 32", len(got))
	}
	for _, f := range got {
		if f == "git push x" {
			t.Error("peel cap not honoured: reached git push x")
		}
	}

	cmd := "git push x"
	for i := 0; i < 12; i++ {
		cmd = "bash -c " + strconv.Quote(cmd)
	}
	unwrapForms(cmd, 0) // must return without panic

	if got, want := unwrapForms("bash -c 'git push x'", 31), []string{"git push x"}; !reflect.DeepEqual(got, want) {
		t.Errorf("depth 31 = %q, want %q", got, want)
	}
	if got := unwrapForms("bash -c 'git push x'", 32); got != nil {
		t.Errorf("depth 32 = %q, want nil", got)
	}
}

func TestElementsFor(t *testing.T) {
	got := elementsFor([]string{"sudo git push x", "ls"})
	want := []string{"sudo git push x", "git push x", "ls"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("elementsFor = %q, want %q", got, want)
	}
}

// Unwrap spec §1: the decision never changes, but across elements the named
// pattern can: the forms of an earlier element come before a later element.
func TestUnwrapNamesEarlierElementFirst(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(rm -rf *)","Bash(curl *)"]}}`)
	if got, pat := p.EvaluateCommand("sudo rm -rf /x; curl y"); got != "deny" || pat != "Bash(rm -rf *)" {
		t.Errorf("EvaluateCommand = %q, %q; want deny, Bash(rm -rf *)", got, pat)
	}
	if got, pat := p.EvaluateCommand("rm -rf /x; curl y"); got != "deny" || pat != "Bash(rm -rf *)" {
		t.Errorf("unwrapped: EvaluateCommand = %q, %q; want deny, Bash(rm -rf *)", got, pat)
	}
}

// Unwrap spec §1: a decision never gets weaker, but it can get stricter.
func TestUnwrapCanStrengthen(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"allow":["Bash(sudo *)"],"deny":["Bash(rm -rf *)"]}}`)
	if got, pat := p.EvaluateCommand("sudo rm -rf /x"); got != "deny" || pat != "Bash(rm -rf *)" {
		t.Errorf("EvaluateCommand = %q, %q; want deny, Bash(rm -rf *)", got, pat)
	}
}

// exec, eval, ksh -c and $'...' words put a command behind them.
func TestUnwrapExecEvalAnsiC(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(rm *)"]}}`)
	for _, c := range []string{
		`exec rm -rf x`,
		`exec -a name rm -rf x`,
		`eval "rm -rf x"`,
		`eval rm -rf x`,
		`eval 'cd y && rm -rf x'`,
		`ksh -c 'rm -rf x'`,
		`$'rm' -rf x`,
		`$'\x72m' -rf x`,
		`$'\162\155' -rf x`,
		`sudo $'rm' -rf x`,
		`bash -c $'rm -rf x'`,
	} {
		if ok, _ := p.CheckCommand(c); !ok {
			t.Errorf("missed: %q", c)
		}
	}
	for _, c := range []string{
		`echo exec rm -rf x`,
		`eval "echo rm x"`,
		`echo $'rm' -rf x`,
		`echo "$'rm' x"`,
		`exec ls`,
		`ksh script.sh rm x`,
	} {
		if ok, _ := p.CheckCommand(c); ok {
			t.Errorf("over-blocked: %q", c)
		}
	}
}
