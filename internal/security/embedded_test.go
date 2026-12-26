package security

import (
	"slices"
	"testing"
)

func TestExtractShellCommands(t *testing.T) {
	// Cases from tests/security.test.ts:623-735 plus quote-style variants.
	cases := []struct {
		lang, code string
		want       []string
	}{
		{"python", `os.system("sudo rm -rf /")`, []string{"sudo rm -rf /"}},
		{"python", `os.system( 'ls' )`, []string{"ls"}},
		{"python", `subprocess.run("sudo apt install vim")`, []string{"sudo apt install vim"}},
		{"python", `subprocess.check_output('whoami', shell=True)`, []string{"whoami"}},
		{"python", `subprocess.run(["rm", "-rf", "/"])`, []string{"rm -rf /"}},
		{"python", `subprocess.call(['sudo', 'reboot'])`, []string{"sudo reboot"}},
		{"javascript", `const r = execSync("sudo apt update")`, []string{"sudo apt update"}},
		{"javascript", "exec(`sudo reboot`)", []string{"sudo reboot"}},
		{"javascript", `spawnSync("sudo", ["rm", "-rf"])`, []string{"sudo"}},
		{"typescript", `execFileSync('sudo', ['ls'])`, []string{"sudo"}},
		{"ruby", `system("sudo rm -rf /tmp")`, []string{"sudo rm -rf /tmp"}},
		{"ruby", "out = `sudo reboot`", []string{"sudo reboot"}},
		{"go", `exec.Command("sudo", "rm", "-rf")`, []string{"sudo"}},
		{"go", "exec.Command(`sh`, `-c`, `x`)", []string{"sh"}},
		// TS parity (checked in node): "_exec(" also hits (?:^|[^.])exec\(, and
		// "->system(" is not preceded by ".", so both are reported.
		{"php", `shell_exec("sudo rm -rf /tmp")`, []string{"sudo rm -rf /tmp", "sudo rm -rf /tmp"}},
		{"php", `system("sudo reboot")`, []string{"sudo reboot"}},
		{"php", `$x->system("a"); passthru('sudo ls'); proc_open("sudo id", $d, $p);`, []string{"a", "sudo ls", "sudo id"}},
		{"php", `$o.system("skipped")`, nil},
		{"php", `exec("sudo halt")`, []string{"sudo halt"}},
		{"rust", `Command::new("sudo").arg("reboot")`, []string{"sudo"}},
		{"javascript", `const x = 1 + 2; console.log(x);`, nil},
		{"perl", `system("sudo reboot")`, nil},
		{"python", `os.system("")`, nil},
	}
	for _, c := range cases {
		if got := extractShellCommands(c.code, c.lang); !slices.Equal(got, c.want) {
			t.Errorf("extractShellCommands(%s, %q) = %q, want %q", c.lang, c.code, got, c.want)
		}
	}
}

func TestCheckCode(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(sudo *)","Bash(rm:*)"]}}`)

	cases := []struct {
		lang, code   string
		cmd, pattern string // pattern "" = allowed
	}{
		{"shell", "echo ok && sudo reboot", "", "Bash(sudo *)"},
		{"shell", "echo ok", "", ""},
		{"python", "import os\nos.system(\"sudo reboot\")\n", "sudo reboot", "Bash(sudo *)"},
		{"python", `subprocess.run(["rm", "-rf", "/"])`, "rm -rf /", "Bash(rm:*)"},
		{"ruby", "puts `echo hi && sudo reboot`", "echo hi && sudo reboot", "Bash(sudo *)"},
		{"go", `exec.Command("rm", "-rf", "/")`, "rm", "Bash(rm:*)"},
		{"rust", `Command::new("rm").arg("-rf")`, "rm", "Bash(rm:*)"},
		{"php", `shell_exec('echo $(sudo id)');`, "echo $(sudo id)", "Bash(sudo *)"},
		{"javascript", `require("child_process").execSync("sudo reboot")`, "sudo reboot", "Bash(sudo *)"},
		{"typescript", `spawn("rm", ["-rf"])`, "rm", "Bash(rm:*)"},
		{"javascript", `console.log("sudo reboot")`, "", ""},
		{"elixir", `System.cmd("sudo", ["reboot"])`, "", ""},
	}
	for _, c := range cases {
		blocked, cmd, pattern := p.CheckCodeMatch(c.lang, c.code)
		if blocked != (c.pattern != "") || cmd != c.cmd || pattern != c.pattern {
			t.Errorf("CheckCodeMatch(%s, %q) = %v, %q, %q; want %q, %q", c.lang, c.code, blocked, cmd, pattern, c.cmd, c.pattern)
		}
		if b2, p2 := p.CheckCode(c.lang, c.code); b2 != blocked || p2 != pattern {
			t.Errorf("CheckCode(%s, %q) = %v, %q; disagrees with CheckCodeMatch", c.lang, c.code, b2, p2)
		}
	}
}

func TestEmbeddedBlockedMessage(t *testing.T) {
	want := `Command blocked by security policy: embedded shell command "sudo reboot" matches deny pattern Bash(sudo *)`
	if got := EmbeddedBlockedMessage("sudo reboot", "Bash(sudo *)"); got != want {
		t.Errorf("got %q", got)
	}
}

func TestEmbeddedMultiline(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(rm *)"]}}`)
	blocked, cmd, _ := p.CheckCodeMatch("python", "import os\nos.system(\"rm -rf x\n y\")")
	if !blocked || cmd != "rm -rf x\n y" {
		t.Errorf("CheckCodeMatch = %v, %q; want true, %q", blocked, cmd, "rm -rf x\n y")
	}
}

func TestEmbeddedRubyBacktickMultiline(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(rm *)"]}}`)
	for _, code := range []string{
		"x = `rm -rf /tmp/a\necho b`",
		"x = `rm -rf /tmp/a`",
		"# don`t do this\nx = `rm -rf /tmp/a`",          // a stray backtick on an earlier line
		"puts \"use ` for shell\"\nx = `rm -rf /tmp/a`", // same, inside a string
		"a = `ls`\nb = `rm -rf\n /x`",                   // a one-line pair before a multi-line command
	} {
		if blocked, _, _ := p.CheckCodeMatch("ruby", code); !blocked {
			t.Errorf("CheckCodeMatch(ruby, %q) not blocked", code)
		}
	}
}

// Code between two one-line pairs is Ruby, not a command: it must not be paired
// into a span and checked.
func TestEmbeddedRubyBetweenPairs(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(rm *)"]}}`)
	if blocked, cmd, _ := p.CheckCodeMatch("ruby", "x = `ls`\nrm = 1\ny = `pwd`"); blocked {
		t.Errorf("blocked on %q", cmd)
	}
}

// Documents a limit (see the shortcut: comment in embedded.go): a stray unpaired
// backtick makes the multi-line branch capture Ruby code, which is then checked
// as a command. It fails closed, so this is a false positive, not a bypass.
func TestEmbeddedRubyStrayBacktickFalsePositive(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(rm *)"]}}`)
	if blocked, _, _ := p.CheckCodeMatch("ruby", "# it`s\nrm = 1\nx = `ls`"); !blocked {
		t.Error("the known false positive no longer happens: update the shortcut: comment and drop this test")
	}
}

// A command given as separate arguments is checked joined, as Python's list is.
func TestCheckCodeArgv(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(git push *)"],"ask":["Bash(git pull *)"]}}`)
	for _, c := range [][2]string{
		{"javascript", `execFileSync("git", ["push", "origin"])`},
		{"typescript", `spawnSync('git', ['push', 'origin'], {stdio: "inherit"})`},
		{"ruby", `system("git", "push", "origin")`},
		{"go", `exec.Command("git", "push", "origin")`},
	} {
		if ok, _ := p.CheckCode(c[0], c[1]); !ok {
			t.Errorf("missed %s: %s", c[0], c[1])
		}
	}
	for _, c := range [][2]string{
		{"javascript", `execFileSync("echo", ["git", "push", "origin"])`},
		{"go", `exec.Command("git", "status"); log("push")`},
	} {
		if ok, _ := p.CheckCode(c[0], c[1]); ok {
			t.Errorf("over-blocked %s: %s", c[0], c[1])
		}
	}
	if pat := p.AskCode("javascript", `execFileSync("git", ["pull", "origin"])`); pat != "Bash(git pull *)" {
		t.Errorf("ask: %q", pat)
	}
}

// An argument stays one word when a list is joined.
func TestCheckCodeArgvQuoting(t *testing.T) {
	p, _, home, _ := newTestPolicy(t)
	writeFile(t, homeSettings(home), `{"permissions":{"deny":["Bash(git push *)","Bash(rm -rf /tmp/*)"]}}`)
	for _, c := range [][2]string{
		{"javascript", `spawnSync("bash", ["-c", "git push origin x"])`},
		{"go", `exec.Command("sh", "-c", "git push origin x")`},
		{"ruby", `system("sh", "-c", "git push origin x")`},
		{"python", `subprocess.run(["bash", "-c", "git push origin x"])`},
		{"go", `exec.CommandContext(ctx, "git", "push", "origin")`},
		{"go", `exec.CommandContext(context.Background(), "git", "push")`},
		{"python", `subprocess.run(["rm", "-rf", "/tmp/my dir"])`},
		{"javascript", `spawnSync("bash", ["-c", "echo 'a'; git push origin x"])`},
	} {
		if ok, _ := p.CheckCode(c[0], c[1]); !ok {
			t.Errorf("missed %s: %s", c[0], c[1])
		}
	}
	for _, c := range [][2]string{
		{"javascript", `spawnSync("git", ["commit", "-m", "wip; git push origin later"])`},
		{"go", `exec.Command("git", "commit", "-m", "wip && git push origin later")`},
		{"ruby", `system("git", "commit", "-m", "it's; git push origin later")`},
	} {
		if ok, _ := p.CheckCode(c[0], c[1]); ok {
			t.Errorf("over-blocked %s: %s", c[0], c[1])
		}
	}
}
