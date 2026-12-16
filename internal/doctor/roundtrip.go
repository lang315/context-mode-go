package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// roundTripTimeout bounds one hook run (PR 5 spec §3.5); tests lower it.
var roundTripTimeout = 5 * time.Second

const (
	roundTripRuns      = 3
	roundTripMaxOutput = 64 << 10 // stdout bytes kept; more is not one JSON object
	roundTripSlow      = 50 * time.Millisecond
	roundTripInput     = `{"session_id":"cmgo-doctor","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls"},"tool_use_id":"cmgo-doctor"}`
)

// checkHookRoundTrip runs `<hookBin> pretooluse` roundTripRuns times, each in
// its own temp CMGO_DIR, and reports the fastest run (PR 5 spec §3.5). It
// stops at the first failed run (plan decision 3).
func checkHookRoundTrip(ctx context.Context, hookBin string) string {
	var best time.Duration
	for i := range roundTripRuns {
		d, reason := hookRun(ctx, hookBin)
		if reason != "" {
			return "[FAIL] Hook round trip: " + reason + " — fix: cmgo install"
		}
		if i == 0 || d < best {
			best = d
		}
	}
	if best > roundTripSlow {
		return fmt.Sprintf("[WARN] Hook round trip: fastest of %d runs took %d ms (over %d ms)", roundTripRuns, best.Milliseconds(), roundTripSlow.Milliseconds())
	}
	return fmt.Sprintf("[OK] Hook round trip: %d ms (fastest of %d)", best.Milliseconds(), roundTripRuns)
}

// hookRun runs the hook once and returns how long it took, or why it failed.
func hookRun(ctx context.Context, hookBin string) (time.Duration, string) {
	dir, err := os.MkdirTemp("", "cmgo-doctor-*")
	if err != nil {
		return 0, err.Error()
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, roundTripTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, hookBin, "pretooluse")
	cmd.Env = append(os.Environ(), "CMGO_DIR="+dir) // the last value of a key wins
	cmd.Stdin = strings.NewReader(roundTripInput)
	var out capWriter
	cmd.Stdout = &out
	// ctx_doctor runs this inside cmgo serve: a hung hook's own children die
	// with it, in its process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 100 * time.Millisecond // a child holding stdout open must not outlive the timeout
	start := time.Now()
	err = cmd.Run()
	d := time.Since(start)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return 0, fmt.Sprintf("timed out after %v", roundTripTimeout)
	}
	if err != nil {
		return 0, err.Error()
	}
	if o := bytes.TrimSpace(out.buf.Bytes()); out.over || len(o) > 0 && (o[0] != '{' || !json.Valid(o)) {
		return 0, fmt.Sprintf("output is not a JSON object: %q", string(o[:min(len(o), 100)]))
	}
	return d, ""
}

// capWriter keeps the first roundTripMaxOutput bytes written to it and
// notes whether more came; it never fails a write.
type capWriter struct {
	buf  bytes.Buffer
	over bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	n := min(len(p), roundTripMaxOutput-w.buf.Len())
	w.buf.Write(p[:n])
	w.over = w.over || n < len(p)
	return len(p), nil
}
