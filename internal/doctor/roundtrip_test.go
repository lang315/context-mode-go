package doctor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestRoundTrip runs fake hook binaries. Each records the CMGO_DIR it got
// and its stdin, so the test can check the temp dirs are gone.
func TestRoundTrip(t *testing.T) {
	ok := regexp.MustCompile(`^\[OK\] Hook round trip: \d+ ms \(fastest of 3\)$`)
	cases := []struct {
		name, body string
		match      func(string) bool
	}{
		{"silent", `exit 0`, ok.MatchString},
		{"json", `echo '{}'`, ok.MatchString},
		{"exit 1", `exit 1`, func(s string) bool { return s == "[FAIL] Hook round trip: exit status 1 — fix: cmgo install" }},
		{"junk", `echo junk`, func(s string) bool {
			return strings.HasPrefix(s, "[FAIL] Hook round trip: ") && strings.Contains(s, "not a JSON object") && strings.HasSuffix(s, " — fix: cmgo install")
		}},
		{"two objects", `echo '{}{}'`, func(s string) bool { return strings.Contains(s, "not a JSON object") }},
		{"slow", `sleep 0.06`, regexp.MustCompile(`^\[WARN\] Hook round trip: fastest of 3 runs took \d+ ms \(over 50 ms\)$`).MatchString},
	}
	for _, c := range cases {
		dir := t.TempDir()
		log := filepath.Join(dir, "dirs")
		hook := script(t, dir, "cmgo-hook", `[ "$1" = pretooluse ] || exit 9
echo "$CMGO_DIR" >> '`+log+`'
cat > "$CMGO_DIR/stdin"
`+c.body)
		got := checkHookRoundTrip(context.Background(), hook)
		if !c.match(got) {
			t.Errorf("%s: %q", c.name, got)
		}
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		dirs := strings.Fields(string(b))
		if want := 3; c.name == "exit 1" || c.name == "junk" || c.name == "two objects" {
			want = 1
			if len(dirs) != want {
				t.Errorf("%s: %d runs, want %d (stop at the first failure)", c.name, len(dirs), want)
			}
		} else if len(dirs) != want {
			t.Errorf("%s: %d runs, want %d", c.name, len(dirs), want)
		}
		seen := map[string]bool{}
		for _, d := range dirs {
			if seen[d] {
				t.Errorf("%s: CMGO_DIR %s used twice", c.name, d)
			}
			seen[d] = true
			if _, err := os.Stat(d); !os.IsNotExist(err) {
				t.Errorf("%s: temp CMGO_DIR %s still exists (%v)", c.name, d, err)
			}
		}
	}
}

// The stdin is the spec §3.5 fixture.
func TestRoundTripInput(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "stdin")
	hook := script(t, dir, "cmgo-hook", `cat > '`+out+`'`)
	checkHookRoundTrip(context.Background(), hook)
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"session_id":"cmgo-doctor","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls"},"tool_use_id":"cmgo-doctor"}`
	if string(b) != want {
		t.Fatalf("stdin %q, want %q", b, want)
	}
}

// Review Focus 4: a hanging hook costs one timeout, not three.
func TestRoundTripStopsAtFirstFailure(t *testing.T) {
	old := roundTripTimeout
	roundTripTimeout = 500 * time.Millisecond
	t.Cleanup(func() { roundTripTimeout = old })
	hook := script(t, t.TempDir(), "cmgo-hook", `sleep 10`)
	start := time.Now()
	got := checkHookRoundTrip(context.Background(), hook)
	if d := time.Since(start); d > 1400*time.Millisecond {
		t.Fatalf("took %v, want one timeout", d)
	}
	if got != "[FAIL] Hook round trip: timed out after 500ms — fix: cmgo install" {
		t.Fatalf("got %q", got)
	}
	if roundTripTimeout = old; old != 5*time.Second {
		t.Fatalf("timeout %v, want 5s", old)
	}
}

// A hung hook that forked leaves no grandchild behind: the whole process
// group is killed at the timeout (ctx_doctor runs inside cmgo serve).
func TestRoundTripKillsProcessGroup(t *testing.T) {
	old := roundTripTimeout
	roundTripTimeout = 500 * time.Millisecond
	t.Cleanup(func() { roundTripTimeout = old })
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	hook := script(t, dir, "cmgo-hook", `sleep 30 &
echo $! > '`+pidFile+`'
sleep 10`)
	if got := checkHookRoundTrip(context.Background(), hook); !strings.Contains(got, "timed out") {
		t.Fatalf("got %q", got)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
	deadline := time.Now().Add(time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("grandchild %d still alive after the check (kill 0: %v)", pid, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Output past 64 KiB is not buffered and is not a JSON object.
func TestRoundTripOutputCap(t *testing.T) {
	hook := script(t, t.TempDir(), "cmgo-hook", `head -c 1048576 /dev/zero | tr '\0' x`)
	want := `[FAIL] Hook round trip: output is not a JSON object: "` + strings.Repeat("x", 100) + `" — fix: cmgo install`
	if got := checkHookRoundTrip(context.Background(), hook); got != want {
		t.Fatalf("got %q", got)
	}
	var w capWriter
	for range 16 {
		if n, err := w.Write(make([]byte, 64<<10)); n != 64<<10 || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if w.buf.Len() > 64<<10 || !w.over {
		t.Fatalf("buffered %d bytes, over %v", w.buf.Len(), w.over)
	}
}
