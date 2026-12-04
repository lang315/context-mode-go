//go:build repro

package security

import "testing"

// Controls: the same inputs without a newline are blocked, so the newline is the cause.
func TestReproC3Control(t *testing.T) {
	p, _, _ := denyPolicy(t, "Bash(rm *)")
	b, _ := p.CheckCommand(`rm "a b"`)
	t.Logf("no-newline shell blocked=%v", b)
	b2, _, _ := p.CheckCodeMatch("python", "import os\nos.system(\"rm -rf x y\")")
	t.Logf("no-newline embedded blocked=%v", b2)
	if !b || !b2 {
		t.Errorf("control failed")
	}
	// trailing-colon forms still work today
	p2, _, _ := denyPolicy(t, "Bash(ls:*)")
	b3, _ := p2.CheckCommand("ls -la")
	b4, _ := p2.CheckCommand("ls")
	t.Logf("ls:* -> %v %v", b3, b4)
}
