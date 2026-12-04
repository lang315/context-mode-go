//go:build repro

package security

import (
	"os"
	"path/filepath"
	"testing"
)

func denyPolicy(t *testing.T, deny ...string) (*Policy, string, string) {
	p, project, home, _ := newTestPolicy(t)
	s := `{"permissions":{"deny":[`
	for i, d := range deny {
		if i > 0 {
			s += ","
		}
		s += `"` + d + `"`
	}
	writeFile(t, sharedSettings(project), s+`]}}`)
	return p, project, home
}

func TestReproC2ColonGlob(t *testing.T) {
	for _, c := range []struct{ rule, cmd string }{
		{"Bash(curl http://evil*)", "curl http://evil.com"},
		{"Bash(git push origin:feature*)", "git push origin:feature1"},
		{"Bash(*host:8080*)", "curl host:8080/x"},
	} {
		p, _, _ := denyPolicy(t, c.rule)
		blocked, _ := p.CheckCommand(c.cmd)
		t.Logf("%s vs %q blocked=%v", c.rule, c.cmd, blocked)
		if !blocked {
			t.Errorf("C2: %s did not block %q", c.rule, c.cmd)
		}
	}
}

func TestReproC3Newline(t *testing.T) {
	for _, c := range []struct{ rule, cmd string }{
		{"Bash(*secret*)", "echo a\nb secret"},
		{"Bash(python3 *)", "python3 - <<'EOF'\nprint(1)\nEOF"},
		{"Bash(rm *)", "rm \"a\nb\""},
	} {
		p, _, _ := denyPolicy(t, c.rule)
		blocked, _ := p.CheckCommand(c.cmd)
		t.Logf("%s vs %q blocked=%v", c.rule, c.cmd, blocked)
		if !blocked {
			t.Errorf("C3: %s did not block %q", c.rule, c.cmd)
		}
	}
	p, _, _ := denyPolicy(t, "Bash(rm *)")
	b, _, _ := p.CheckCodeMatch("python", "import os\nos.system(\"rm -rf x\n y\")")
	t.Logf("embedded multi-line blocked=%v", b)
	if !b {
		t.Errorf("C3 embedded not blocked")
	}
}

func TestReproC4ReadAnchors(t *testing.T) {
	_, project, home, _ := newTestPolicy(t)
	abs := filepath.Join(project, "abs", "a.txt")
	writeFile(t, abs, "x")
	rel := filepath.Join(project, "secrets", "k.txt")
	writeFile(t, rel, "x")
	writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(/`+filepath.Join(project, "abs")+`/**)","Read(./secrets/**)"]}}`)
	p := NewPolicy(project, home)
	for _, path := range []string{abs, rel, "secrets/k.txt"} {
		err := p.CheckReadPath(path)
		t.Logf("deny anchors vs %s err=%v", path, err)
		if err == nil {
			t.Errorf("C4: %s allowed", path)
		}
	}
	out := filepath.Join(home, "ok", "f.txt")
	writeFile(t, out, "x")
	writeFile(t, sharedSettings(project), `{"permissions":{"allow":["Read(~/ok/**)"]}}`)
	t.Setenv("HOME", home)
	p = NewPolicy(project, home)
	err := p.CheckReadPath(out)
	t.Logf("~/ allow vs %s err=%v", out, err != nil)
	if err != nil {
		t.Errorf("C4: ~/ allow not honoured")
	}
	// deny ~/ anchor for a path inside project? use home-as-project
	writeFile(t, sharedSettings(project), `{"permissions":{"deny":["Read(~/.ssh/**)"]}}`)
	p = NewPolicy(home, home)
	writeFile(t, filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"deny":["Read(~/.ssh/**)"]}}`)
	writeFile(t, filepath.Join(home, ".ssh", "id"), "k")
	err = p.CheckReadPath(filepath.Join(home, ".ssh", "id"))
	t.Logf("~/.ssh deny (project=home) err=%v", err)
	if err == nil {
		t.Errorf("C4: Read(~/.ssh/**) did not deny")
	}
}

func TestReproC7NonExistingViaSymlink(t *testing.T) {
	p, project, _, _ := newTestPolicy(t)
	outside := t.TempDir()
	symlink(t, outside, filepath.Join(project, "link"))
	path := filepath.Join(project, "link", "new.txt")
	err := p.CheckReadPath(path)
	t.Logf("nonexistent via symlink err=%v", err)
	if err == nil {
		t.Errorf("C7: boundary passed for %s (real target %s)", path, outside)
	}
	os.WriteFile(filepath.Join(outside, "e.txt"), []byte("x"), 0o644)
	t.Logf("existing via symlink blocked=%v", p.CheckReadPath(filepath.Join(project, "link", "e.txt")) != nil)
}

func TestReproC8BOM(t *testing.T) {
	p, project, _, warn := newTestPolicy(t)
	writeFile(t, sharedSettings(project), "\xef\xbb\xbf"+`{"permissions":{"deny":["Bash(sudo *)"]}}`)
	blocked, _ := p.CheckCommand("sudo ls")
	t.Logf("BOM blocked=%v warn=%q", blocked, warn.String())
	if !blocked {
		t.Errorf("C8: BOM file dropped all deny rules")
	}
	writeFile(t, sharedSettings(project), `{bad json`)
	p2 := NewPolicy(project, t.TempDir())
	b2, _ := p2.CheckCommand("sudo ls")
	t.Logf("malformed blocked=%v (fail-open; no env switch exists)", b2)
}
