package executor

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// bgPgids returns the recorded background process groups.
func bgPgids(e *Executor) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for pgid := range e.bg {
		out = append(out, strconv.Itoa(pgid))
	}
	return out
}

// A Background run detaches at once: its group outlives the request and keeps
// its temp dir until Shutdown, which kills it and clears the registry.
func TestBackgroundSurvivesRequestUntilShutdown(t *testing.T) {
	e := newTestExec(t)
	t.Cleanup(e.Shutdown)
	marker := filepath.Join(t.TempDir(), "tmpdir")
	ctx, cancel := context.WithCancel(context.Background())
	res, err := e.Run(ctx, Request{Language: Shell, Code: `echo "$TMPDIR" > ` + shQuote(marker) + `; exec sleep 7735`, Background: true})
	if err != nil || !res.Backgrounded || res.TimedOut || res.ExitCode != 0 || res.Pid <= 0 {
		t.Fatalf("got %+v, %v", res, err)
	}
	cancel() // the request ending must not kill a backgrounded group
	var dir string
	for deadline := time.Now().Add(5 * time.Second); dir == ""; time.Sleep(50 * time.Millisecond) {
		b, _ := os.ReadFile(marker)
		dir = strings.TrimSpace(string(b))
		if time.Now().After(deadline) {
			t.Fatal("background run never wrote its TMPDIR")
		}
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("backgrounded run's temp dir removed: %v", err)
	}
	pgids := bgPgids(e)
	if len(pgids) != 1 || !alive("-g", pgids[0]) || !alive("-f", "sleep 7735") {
		t.Fatalf("backgrounded group not running (pgids %v)", pgids)
	}
	e.Shutdown()
	time.Sleep(200 * time.Millisecond)
	if alive("-g", pgids[0]) || alive("-f", "sleep 7735") {
		t.Fatal("Shutdown left the group running")
	}
	if len(bgPgids(e)) != 0 {
		t.Fatal("Shutdown did not clear the registry")
	}
}

func TestBackgroundJSKeepAlive(t *testing.T) {
	e := newTestExec(t)
	if e.runtime(JavaScript) == "" {
		t.Skip("no JS runtime")
	}
	t.Cleanup(e.Shutdown)
	// The setInterval keep-alive holds a background JS run open until Shutdown.
	res := run(t, e, Request{Language: JavaScript, Code: `console.log("up")`, Background: true})
	if !res.Backgrounded {
		t.Fatalf("got %+v", res)
	}
	time.Sleep(500 * time.Millisecond)
	pgids := bgPgids(e)
	if len(pgids) != 1 || !alive("-g", pgids[0]) {
		t.Fatalf("JS group %v not running", pgids)
	}
	e.Shutdown()
	time.Sleep(200 * time.Millisecond)
	if alive("-g", pgids[0]) {
		t.Fatalf("JS group %v still running after Shutdown", pgids)
	}
}

func TestRunBackground(t *testing.T) {
	e := newTestExec(t)
	t.Cleanup(e.Shutdown)
	start := time.Now()
	res, err := e.Run(context.Background(), Request{Language: Shell, Code: `sleep 30`, Background: true})
	if err != nil || !res.Backgrounded || res.Pid <= 0 {
		t.Fatalf("got %+v, %v", res, err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Background took %v", d)
	}
	if err := syscall.Kill(res.Pid, 0); err != nil {
		t.Fatalf("detached pid %d not running: %v", res.Pid, err)
	}
	e.Shutdown()
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(res.Pid, 0) != syscall.ESRCH {
		if time.Now().After(deadline) {
			t.Fatalf("pid %d still running 2 s after Shutdown", res.Pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A background run that exits is forgotten: its pid leaves the registry, so
// Shutdown cannot signal a reused pid, and its temp dir is removed.
func TestBackgroundExitCleansUp(t *testing.T) {
	e := newTestExec(t)
	t.Cleanup(e.Shutdown)
	marker := filepath.Join(t.TempDir(), "tmpdir")
	res := run(t, e, Request{Language: Shell, Code: `echo "$TMPDIR" > ` + shQuote(marker), Background: true})
	if !res.Backgrounded || res.Pid <= 0 {
		t.Fatalf("got %+v", res)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(bgPgids(e)) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("pid %d still registered after exit: %v", res.Pid, bgPgids(e))
		}
		time.Sleep(20 * time.Millisecond)
	}
	b, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	dir := strings.TrimSpace(string(b))
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			os.RemoveAll(dir)
			t.Fatalf("temp dir %s left after exit", dir)
		}
	}
}
