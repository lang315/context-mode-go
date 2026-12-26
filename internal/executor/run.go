package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Request is one ctx_execute run or ctx_batch command.
type Request struct {
	Language   Language
	Code       string
	Timeout    time.Duration // 0 = none; also bounds a Background run
	Background bool          // start the process, detach at once and return its pid; stdout/stderr go to /dev/null
	CtxFile    string        // absolute path exported as env CTX_FILE; "" = not set
}

// Result is what the run produced. ExitCode is 1 on timeout.
type Result struct {
	Stdout, Stderr         string
	ExitCode               int
	TimedOut, Backgrounded bool   // Backgrounded: started with Background and detached
	SandboxBytes           int64  // bytes a ctx_execute JS/TS or Python run read through files or the network
	Measured               bool   // the run was instrumented and exited, so SandboxBytes is a real count (0 may be true)
	Pid                    int    // the detached process's pid (Background only)
	Held                   bool   // the process exited while a child still held stdout/stderr open
	Signal                 string // "SIGKILL" and the like when a signal cmgo did not send ended the process, else ""
}

// Run writes the script to a fresh temp dir, runs it, and removes the dir unless the
// run was backgrounded. The error is only for "cannot run" (missing runtime, temp dir).
// Port of executor.ts:282-330 (execute/executeFile) and 377-407 (rust compile + run).
func (e *Executor) Run(ctx context.Context, r Request) (Result, error) {
	dir, err := os.MkdirTemp(osTempDir(), ".cmgo-")
	if err != nil {
		return Result{}, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	code := prepareCode(r.Language, r.Code, e.projectDir, r.Background)
	script, err := writeScript(dir, r.Language, code, os.Getenv("PATH"))
	if err != nil {
		return Result{}, err
	}
	argv, err := e.command(r.Language, script)
	if err != nil {
		return Result{}, err
	}
	cwd := e.projectDir
	env := buildEnv(os.Environ(), dir)
	if r.CtxFile != "" {
		env = append(env, "CTX_FILE="+r.CtxFile)
	}

	countsFile := ""
	if r.Language == Python && !r.Background && e.getenv("CMGO_PY_COUNTERS") != "0" {
		countsFile = filepath.Join(dir, ".counts")
		argv = pyArgv(argv[0], countsFile, script)
	}

	if r.Language == Rust {
		bin := strings.TrimSuffix(script, ".rs")
		limit := 60 * time.Second // a hung compile must not run forever
		if r.Timeout > 0 && r.Timeout < limit {
			limit = r.Timeout
		}
		c := e.spawn(ctx, []string{argv[0], script, "-o", bin}, dir, env, limit)
		if c.ExitCode != 0 {
			msg := c.Stderr
			if msg == "" && c.TimedOut {
				msg = "spawnSync rustc ETIMEDOUT"
			}
			return Result{Stderr: "Compilation failed:\n" + msg, ExitCode: 1}, nil
		}
		argv = []string{bin}
	}

	if r.Background {
		res, err := e.detach(argv, cwd, env, dir, r.Timeout)
		keep = err == nil
		return res, err
	}
	res := e.spawn(ctx, argv, cwd, env, r.Timeout)
	if countsFile != "" {
		res.SandboxBytes = readPyCounts(countsFile)
		res.Measured = true
	}
	if strings.HasPrefix(code, jsCounters) { // only a wrapJS run reports counts
		res.Stderr, res.SandboxBytes = takeCounters(res.Stderr)
		res.Measured = true
	}
	return res, nil
}

// spawn runs argv in its own process group. Port of executor.ts:409-571.
// Timeout or the output cap SIGKILLs the whole group.
func (e *Executor) spawn(ctx context.Context, argv []string, cwd string, env []string, timeout time.Duration) Result {
	runCtx, kill := context.WithCancel(context.Background())
	defer kill()
	stop := context.AfterFunc(ctx, kill)
	defer stop()

	out := &capture{max: e.hardCap, kill: kill}
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = cwd, env
	cmd.Stdout, cmd.Stderr = stream{out, &out.stdout}, stream{out, &out.stderr}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return Result{Stderr: err.Error(), ExitCode: 1}
	}
	pgid := cmd.Process.Pid
	e.mu.Lock()
	e.fg[pgid] = struct{}{}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.fg, pgid)
		e.mu.Unlock()
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var expired <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		expired = t.C
	}
	timedOut, held := false, false
	select {
	case err := <-done:
		// shortcut: Go reports a cut pipe (ErrWaitDelay) only for a zero exit; a held pipe after a non-zero exit is not flagged.
		held = errors.Is(err, exec.ErrWaitDelay)
		syscall.Kill(-pgid, syscall.SIGKILL) // leftover grandchildren; ESRCH when none, ignored
	case <-expired:
		timedOut = true
		kill()
		<-done
	}

	signal := ""
	if ps := cmd.ProcessState; ps != nil && !timedOut && ctx.Err() == nil {
		if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			signal = unix.SignalName(ws.Signal())
		}
	}
	code := 1 // signaled (ExitCode -1), timed out, or no ProcessState
	if ps := cmd.ProcessState; ps != nil && ps.ExitCode() >= 0 && !timedOut {
		code = ps.ExitCode()
	}
	out.mu.Lock()
	defer out.mu.Unlock()
	stderr := out.stderr.String()
	if out.exceeded {
		signal = ""
		stderr += fmt.Sprintf("\n[output capped at %.0fMB — process killed]", float64(e.hardCap)/1024/1024)
	}
	return Result{Stdout: out.stdout.String(), Stderr: stderr, ExitCode: code, TimedOut: timedOut, Held: held, Signal: signal}
}

// detach starts argv in its own process group with no output and returns at
// once. The group is recorded for Shutdown until the leader exits; then a
// goroutine reaps it, forgets the pid (it may be reused) and removes dir. A
// leader still running after timeout is SIGKILLed with its group (0 = never).
// shortcut: children a finished leader left behind outlive timeout and Shutdown,
// as the group id may be reused by then; track the members if that matters.
func (e *Executor) detach(argv []string, cwd string, env []string, dir string, timeout time.Duration) (Result, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = cwd, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	pid := cmd.Process.Pid
	e.mu.Lock()
	e.bg[pid] = struct{}{}
	e.mu.Unlock()
	var bound *time.Timer
	if timeout > 0 {
		bound = time.AfterFunc(timeout, func() { syscall.Kill(-pid, syscall.SIGKILL) })
	}
	go func() {
		cmd.Wait()
		if bound != nil {
			bound.Stop()
		}
		e.mu.Lock()
		delete(e.bg, pid)
		e.mu.Unlock()
		os.RemoveAll(dir)
	}()
	return Result{Backgrounded: true, Pid: pid}, nil
}

// capture collects stdout and stderr under one combined byte cap.
type capture struct {
	mu             sync.Mutex
	stdout, stderr bytes.Buffer
	total, max     int64
	exceeded       bool
	kill           func()
}

type stream struct {
	c   *capture
	buf *bytes.Buffer
}

// Write never fails: an error would abort Go's pipe copy and leave the child blocked.
// Like TS, the chunk that crosses the cap is dropped whole and the group killed once.
func (s stream) Write(p []byte) (int, error) {
	c := s.c
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total += int64(len(p))
	if c.total <= c.max {
		s.buf.Write(p)
	} else if !c.exceeded {
		c.exceeded = true
		c.kill()
	}
	return len(p), nil
}
