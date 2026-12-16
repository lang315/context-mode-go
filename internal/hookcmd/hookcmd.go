// Package hookcmd runs one Claude Code hook fire (hooks spec §1-§4). It is
// what cmgo-hook executes; it links no MCP server, executor or fetcher, so a
// hook process starts fast.
package hookcmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lang315/context-mode-go/internal/capture"
	"github.com/lang315/context-mode-go/internal/compact"
	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/procinfo"
	"github.com/lang315/context-mode-go/internal/routing"
	"github.com/lang315/context-mode-go/internal/security"
	"github.com/lang315/context-mode-go/internal/state"
	"github.com/lang315/context-mode-go/internal/store"
)

// stdinTimeout bounds the stdin read (spec §1.2). It is a fallback: Claude
// Code closes stdin. A var so the test need not wait 2 s.
var stdinTimeout = 2 * time.Second

// dbBusyTimeout bounds every wait for the shared DB's lock. Claude Code waits
// for the hook process to exit, so on BUSY the hook drops its events and
// logs one line (spec §1.2) instead of stalling the session.
const dbBusyTimeout = 2 * time.Second

// procLookup reads the process table for the Claude Code pid that
// SessionStart records; a var so tests need not run under Claude Code.
var procLookup = procinfo.System()

// guidanceMaxAge is how long a guidance marker dir is kept (spec §4).
const guidanceMaxAge = 7 * 24 * time.Hour

// IO is what a hook fire talks over; tests inject env, cwd, stdin and clock.
type IO struct {
	Getenv func(string) string
	Getwd  func() (string, error)
	Stdin  io.Reader
	Stdout io.Writer
	Now    func() time.Time
}

// hookCtx is one parsed hook fire.
type hookCtx struct {
	in     *hookio.Object
	cfg    config.Config
	sid    string
	runDir string // $CMGO_DIR/run: guidance markers and MCP sentinels
	getenv func(string) string
	out    io.Writer
	now    time.Time
}

// hookHandlers maps a hook event name to its handler.
var hookHandlers = map[string]func(*hookCtx) error{
	"pretooluse":         preToolUse,
	"posttooluse":        postToolUse,
	"posttoolusefailure": postToolUseFailure,
	"userpromptsubmit":   userPromptSubmit,
	"stop":               stop,
	"sessionstart":       sessionStart,
	"precompact":         preCompact,
}

// Run runs one hook fire and always exits 0 (spec §1.2): an error or panic
// is appended to $CMGO_DIR/hook-errors.log and nothing more is printed. The
// statusline event is not a hook fire and has its own rules (statusLine).
func Run(event string, hio IO) int {
	if event == "statusline" {
		statusLine(hio)
		return 0
	}
	h, ok := hookHandlers[event]
	if !ok {
		return 0
	}
	defer func() {
		if r := recover(); r != nil {
			logHookError(hio.Getenv, event, fmt.Errorf("panic: %v", r))
		}
	}()
	if err := runHook(h, hio); err != nil {
		logHookError(hio.Getenv, event, err)
	}
	return 0
}

func runHook(h func(*hookCtx) error, hio IO) error {
	raw, err := readStdin(hio.Stdin)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil // spec §1.2: empty stdin, no output
	}
	in, err := hookio.ParseObject(raw)
	if err != nil {
		return err
	}
	getwd := hio.Getwd
	if cwd, ok := in.String("cwd"); ok && cwd != "" {
		getwd = func() (string, error) { return cwd, nil }
	}
	cfg, err := config.Load(hio.Getenv, getwd)
	if err != nil {
		return err
	}
	return h(&hookCtx{
		in:     in,
		cfg:    cfg,
		sid:    hookio.SessionID(in, hio.Getenv, os.Getppid()),
		runDir: filepath.Join(cfg.DataDir, "run"),
		getenv: hio.Getenv,
		out:    hio.Stdout,
		now:    hio.Now(),
	})
}

// readStdin reads the whole payload, giving up after stdinTimeout. The
// reader goroutine is left blocked on timeout; the process exits anyway.
func readStdin(r io.Reader) ([]byte, error) {
	type result struct {
		b   []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		b, err := hookio.ReadInput(r)
		ch <- result{b, err}
	}()
	select {
	case res := <-ch:
		return res.b, res.err
	case <-time.After(stdinTimeout):
		return nil, errors.New("stdin: no end of input within " + stdinTimeout.String())
	}
}

// hookLogMax is the hook-errors.log size past which it moves to .1 (PR 5 spec §4).
const hookLogMax = 1 << 20

// logHookError appends one line to $CMGO_DIR/hook-errors.log, best effort.
// A log over hookLogMax is first renamed to hook-errors.log.1, replacing an
// older one. Two hooks rotating at once can lose lines, or in the worst case
// the full log (the second rename moves the first hook's new, small log over
// .1); accepted for an error log (PR 5 spec §4).
func logHookError(getenv func(string) string, event string, err error) {
	// The project dir does not affect DataDir, so a failed parse can still log.
	cfg, cerr := config.Load(getenv, func() (string, error) { return "/", nil })
	if cerr != nil {
		return
	}
	if os.MkdirAll(cfg.DataDir, 0o755) != nil {
		return
	}
	path := filepath.Join(cfg.DataDir, "hook-errors.log")
	if fi, err := os.Stat(path); err == nil && fi.Size() > hookLogMax {
		os.Rename(path, path+".1")
	}
	f, ferr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if ferr != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s pid=%d %s: %v\n", time.Now().Format(time.RFC3339), os.Getpid(), event, err)
}

// openStore opens cmgo.db with the hooks' short busy timeout.
func (h *hookCtx) openStore() (*store.Store, error) {
	return store.OpenWith(h.cfg.DBPath, store.Options{BusyTimeout: dbBusyTimeout})
}

// insertEvents writes evs in one transaction; with none it does not open the
// store at all (spec §1.1).
func (h *hookCtx) insertEvents(sourceHook string, evs []store.Event) error {
	if len(evs) == 0 {
		return nil
	}
	st, err := h.openStore()
	if err != nil {
		return err
	}
	defer st.Close()
	// A session started before cmgo was installed is linked here, so the
	// server's stats reach it (stats spec §1.2).
	_, err = st.InsertEventsAndLink(h.sid, h.cfg.ProjectKey, sourceHook, evs, func() (int, time.Time) {
		return procinfo.Claude(os.Getpid(), procLookup)
	})
	return err
}

// notNull is JS `input[key] != null`: present and not JSON null.
func notNull(in *hookio.Object, key string) bool {
	raw, ok := in.Get(key)
	return ok && string(bytes.TrimSpace(raw)) != "null"
}

// preToolUse routes the call (spec §2) and writes the decision before it
// opens the store, so the DB never delays Claude Code.
func preToolUse(h *hookCtx) error {
	tool, _ := h.in.String("tool_name")
	input, ok := h.in.Object("tool_input")
	if !ok {
		input = &hookio.Object{}
	}
	subagent := notNull(h.in, "agent_id") || notNull(h.in, "agent_type")
	cwd, _ := h.in.String("cwd") // relative paths in a Bash command resolve against it
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	dec := routing.Route(tool, input, subagent, routing.Deps{
		Cwd:        cwd,
		Home:       h.cfg.Home,
		ProjectDir: h.cfg.ProjectDir,
		SessionID:  h.sid,
		RunDir:     h.runDir,
		Policy:     security.NewPolicyDir(h.cfg.ProjectDir, h.cfg.ClaudeDir, h.cfg.Home),
		Getenv:     h.getenv,
		MCPReady:   func() bool { return routing.MCPReady(h.runDir) },
	})
	if out := routing.Format(dec); out != nil {
		if _, err := h.out.Write(out); err != nil {
			return err
		}
	}
	return h.insertEvents("PreToolUse", routing.Events(tool, dec))
}

// postToolUse compacts a large main-session Bash result (bash-compact spec
// §1), then records the kept extractors' events (spec §3.3) from the original
// response. A failed compaction prints nothing, so the model keeps the
// original; its error is returned with the events' error, to be logged.
func postToolUse(h *hookCtx) error {
	tool, _ := h.in.String("tool_name")
	if handled, err := recordCallAgent(h, tool); handled {
		return err
	}
	input, _ := h.in.Object("tool_input")
	resp, _ := h.in.Get("tool_response") // nil when absent
	cerr := compactBash(h, tool, input)
	return errors.Join(h.insertEvents("PostToolUse", capture.PostToolUse(tool, input, resp, h.cfg.Home)), cerr)
}

// compactBash replaces a large Bash result, in the main session or a
// subagent, with compact.Text after indexing the original as
// "bash:<intent>#<tool_use_id>" (bash-compact spec §1-§2, PR 4 spec §7.1,
// subagent-compact spec §1). A result Claude Code persisted to a file is read
// whole from that file instead (PR 4 spec §7); if the file fails a check,
// nothing is printed, so Claude Code's own preview and path reach the model.
// The pointer names a file with the whole output: Claude Code's, or one this
// hook writes (subagent-compact spec §2-§3); without one it is
// compact.Pointer. It prints nothing whenever a condition fails or the store
// write fails.
func compactBash(h *hookCtx, tool string, input *hookio.Object) (rerr error) {
	if tool != "Bash" || input == nil {
		return nil
	}
	agentType := ""
	if agentID, _ := h.in.String("agent_id"); agentID != "" { // a subagent call, as recordCallAgent
		if h.getenv("CMGO_SUBAGENT_COMPACT") == "0" {
			return nil
		}
		if agentType, _ = h.in.String("agent_type"); agentType == "" {
			agentType = "subagent"
		}
	}
	threshold := compact.MinBytes(h.getenv)
	resp, ok := h.in.Object("tool_response")
	if threshold == 0 || !ok {
		return nil
	}
	if img, _ := resp.Bool("isImage"); img {
		return nil
	}
	stdout, _ := resp.String("stdout")
	stderr, _ := resp.String("stderr")
	persisted, _ := resp.String("persistedOutputPath")
	output := compact.Output(stdout, stderr)
	if persisted == "" && (len(output) <= threshold || len(output) > compact.MaxBytes) {
		return nil
	}
	command, _ := input.String("command")
	id, _ := h.in.String("tool_use_id")
	if id == "" || strings.Contains(command, compact.FullMarker) || routing.ReadsFiles(command) || !routing.MCPReady(h.runDir) {
		return nil
	}
	pointer := compact.Pointer
	if persisted != "" {
		// The file holds stdout only; stderr comes from the payload.
		text, ok, outside := readPersisted(persisted, h.cfg.ClaudeDir, h.sid)
		if outside {
			return errPersistedOutside
		}
		if !ok {
			return nil
		}
		if output = compact.Output(text, stderr); len(output) <= threshold {
			return nil
		}
		fileLine := compact.FileLine(persisted, stderr != "", text)
		pointer = func(intent, handle string, n int) string {
			return fileLine + "\n" + compact.HandleLine(intent, handle, n)
		}
	}
	// Not persisted: this hook writes the whole output to full, after the
	// store opens. A refused path is returned (logged) on every exit after the
	// size check, so a call that is not compacted logs nothing.
	full := ""
	var pathErr error
	if persisted == "" {
		tp, _ := h.in.String("transcript_path")
		p, err := fullPath(h.cfg.ClaudeDir, tp, h.sid, id)
		switch {
		case err == nil:
			full = p
			fileLine := compact.FileLine(full, false, output)
			pointer = func(intent, handle string, n int) string {
				return fileLine + "\n" + compact.HandleLine(intent, handle, n)
			}
		case tp != "":
			pathErr = err
		}
	}
	intent, _ := input.String("description")
	if intent = hookio.JSTrim(intent); intent == "" {
		intent, _, _ = strings.Cut(command, "\n")
	}
	// The size check and the stats use the longest handle, so the stats write
	// stays in the index transaction; the printed text names the real one.
	body := compact.Body(output)
	worst := compact.WithPointer(body, pointer(intent, "s"+strings.Repeat("z", 10), len(output)))
	if len(worst) >= len(output) {
		return nil
	}
	if pathErr != nil {
		defer func() { rerr = errors.Join(pathErr, rerr) }()
	}
	st, err := h.openStore()
	if err != nil {
		return err
	}
	defer st.Close()
	var file *fullFile
	if full != "" {
		f, err := writeFull(full, output)
		if err != nil {
			// No file: the old pointer, which is shorter, so worst still holds.
			defer func() { rerr = errors.Join(err, rerr) }()
			pointer = compact.Pointer
		} else {
			file = &f
			defer f.Close()
		}
	}
	kept := min(int64(len(output)-len(worst)), compact.MaxBytes)
	if persisted != "" {
		kept = 0 // the model would otherwise see only Claude Code's 2 KB preview (PR 4 plan decision 7)
	}
	k := store.Key{Project: h.cfg.ProjectKey, Worktree: h.cfg.Worktree, Session: h.sid}
	sid, err := st.IndexBashOutput(k, compact.Label(intent, id), output, store.ChunkPlainText(output, 20), int64(len(worst)), kept, agentType)
	if err != nil {
		if file != nil {
			file.remove()
		}
		return err
	}
	text := compact.WithPointer(body, pointer(intent, store.SourceHandle(sid), len(output)))
	interrupted, _ := resp.Bool("interrupted")
	_, err = io.WriteString(h.out, `{"hookSpecificOutput":{"hookEventName":"PostToolUse","updatedToolOutput":{"stdout":`+
		string(hookio.QuoteString(text))+`,"stderr":"","interrupted":`+strconv.FormatBool(interrupted)+`,"isImage":false}}}`+"\n")
	return err
}

func postToolUseFailure(h *hookCtx) error {
	tool, _ := h.in.String("tool_name")
	if handled, err := recordCallAgent(h, tool); handled {
		return err
	}
	return h.insertEvents("PostToolUseFailure", capture.PostToolUseFailure(tool, h.in))
}

func userPromptSubmit(h *hookCtx) error {
	prompt, ok := h.in.String("prompt")
	if !ok {
		prompt, _ = h.in.String("message") // TS: input.prompt ?? input.message ?? ""
	}
	return h.insertEvents("UserPromptSubmit", capture.UserPrompt(prompt))
}

// stop always records turn_end, then prints {} as TS stop.mjs does.
func stop(h *hookCtx) error {
	active, _ := h.in.Bool("stop_hook_active")
	var msg *string
	if s, ok := h.in.String("last_assistant_message"); ok {
		msg = &s
	}
	// TS stop.mjs prints after its try/catch: a failed write must not swallow
	// the output, so print first and still return the write error to be logged.
	_, werr := io.WriteString(h.out, "{}\n")
	if err := h.insertEvents("Stop", []store.Event{capture.Stop(active, msg)}); err != nil {
		return err
	}
	return werr
}

// preCompact records the compaction (spec §2.1) and prints {} as TS
// precompact.mjs does, first, so a DB error cannot swallow it.
func preCompact(h *hookCtx) error {
	_, werr := io.WriteString(h.out, "{}\n")
	st, err := h.openStore()
	if err != nil {
		return err
	}
	defer st.Close()
	if _, _, err := st.CompactSession(h.sid, h.cfg.ProjectKey); err != nil {
		return err
	}
	return werr
}

// sessionStart prints routing.SessionStartLine for every source (upstream
// surface spec §2.6), then
// records the session's Claude Code pid (stats spec §1.2). Startup also
// prunes old guidance markers and records the rule and session_start events;
// resume records session_start; compact adds the state block (PR 4 spec §4).
func sessionStart(h *hookCtx) error {
	block := routing.SessionStartLine
	src, _ := h.in.String("source")
	if raw, ok := h.in.Get("source"); !ok || string(raw) == "null" {
		src = "startup" // TS: input.source ?? "startup"
	}
	if src == "compact" {
		return h.sessionCompact(block)
	}
	if err := h.printSessionStart(block); err != nil {
		return err
	}
	var evs []store.Event
	switch src {
	case "startup":
		routing.PruneGuidance(h.runDir, h.now, guidanceMaxAge)
		evs = append(capture.SessionStartRules(h.cfg.Home, h.cfg.ProjectDir), capture.SessionStartEvent(src, h.cfg.ProjectDir, h.now))
	case "resume":
		evs = []store.Event{capture.SessionStartEvent(src, h.cfg.ProjectDir, h.now)}
	}
	st, err := h.openStore()
	if err != nil {
		return err
	}
	defer st.Close()
	return h.recordSession(st, evs)
}

// recordSession writes the session's Claude Code pid first: a server call
// written before it is tagged with the previous session's window (stats spec
// §1.2). Then it records evs.
func (h *hookCtx) recordSession(st *store.Store, evs []store.Event) error {
	if err := st.SetSessionCC(h.sid, h.cfg.ProjectKey, procinfo.ClaudePID(os.Getpid(), procLookup)); err != nil {
		return err
	}
	_, err := st.InsertEvents(h.sid, h.cfg.ProjectKey, "SessionStart", evs)
	return err
}

func (h *hookCtx) printSessionStart(context string) error {
	_, err := io.WriteString(h.out, `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":`+
		string(hookio.QuoteString(context))+"}}\n")
	return err
}

// sessionCompact appends the state block of this project's session to block
// (PR 4 spec §4), then records resume_completed (when the session has an
// event) and session_start. The block needs the events, so the read comes
// before the output; a failed read prints block alone. Writes come after.
func (h *hookCtx) sessionCompact(block string) error {
	st, err := h.openStore()
	if err != nil {
		return errors.Join(err, h.printSessionStart(block))
	}
	defer st.Close()
	in, err := st.StateInput(h.cfg.ProjectKey, h.sid)
	if err != nil {
		return errors.Join(err, h.printSessionStart(block))
	}
	context := block
	if !in.Empty() {
		context += "\n" + state.Render(in, routing.ToolPrefix, state.CmgoMoreTail)
	}
	var add []store.Event
	if in.Upto > 0 {
		add = append(add, store.Event{Type: "resume_completed", Category: "session-resume", Priority: 1,
			Data: "Session resumed from compact. Prior events loaded."})
	}
	if err := h.printSessionStart(context); err != nil {
		return err
	}
	return h.recordSession(st, append(add, capture.SessionStartEvent("compact", h.cfg.ProjectDir, h.now)))
}
