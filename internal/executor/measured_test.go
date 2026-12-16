package executor

import (
	"os"
	"testing"
	"time"
)

// Measured says whether the run could report SandboxBytes: JS/TS and Python
// with counters on, not detached. Everything else (shell, other languages,
// Python with the switch off, a run still going when Run returns) has no
// counts, so its kept bytes are unknown.
func TestResultMeasured(t *testing.T) {
	cases := []struct {
		name string
		req  Request
		off  bool // CMGO_PY_COUNTERS=0
		want bool
	}{
		{"javascript", Request{Language: JavaScript, Code: "console.log(1)"}, false, true},
		{"typescript", Request{Language: TypeScript, Code: "console.log(1)"}, false, true},
		{"ruby", Request{Language: Ruby, Code: "puts 1"}, false, false},
		{"shell", Request{Language: Shell, Code: "echo 1"}, false, false},
		{"python", Request{Language: Python, Code: "print(1)"}, false, true},
		{"python counters off", Request{Language: Python, Code: "print(1)"}, true, false},
		// Detached at once: still running when Run returns, so nothing was counted.
		{"python background", Request{Language: Python, Code: "print(1)", Background: true}, false, false},
		{"javascript background", Request{Language: JavaScript, Code: "console.log(1)", Background: true}, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newTestExec(t)
			t.Cleanup(e.Shutdown)
			if e.runtime(c.req.Language) == "" {
				t.Skipf("%s runtime not installed", c.req.Language)
			}
			if c.off {
				e.getenv = func(k string) string {
					if k == "CMGO_PY_COUNTERS" {
						return "0"
					}
					return os.Getenv(k)
				}
			}
			if c.req.Timeout == 0 {
				c.req.Timeout = 60 * time.Second
			}
			res := run(t, e, c.req)
			t.Cleanup(func() { e.Shutdown() })
			if res.Measured != c.want {
				t.Errorf("Measured = %v, want %v", res.Measured, c.want)
			}
		})
	}
}
