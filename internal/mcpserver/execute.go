package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lang315/context-mode-go/internal/executor"
	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/security"
	"github.com/lang315/context-mode-go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// v2 values (upstream surface spec §2.2).
const (
	execTimeoutMS    = 600000 // EXEC_TIMEOUT_MS
	execPreviewBytes = 4096   // EXEC_PREVIEW_BYTES
	echoMaxBytes     = 256    // ECHO_MAX_BYTES
	labelMaxChars    = 80     // SOURCE_LABEL_MAX_CHARS, in code points
	holdNote         = "note: the command ended while a background process still held its output; that process was stopped, so output it would write later does not exist."
	timeoutFix       = " ms. Fix: pass background: true."
	cancelledLine    = "Cancelled."
)

var executeSpec = toolSpec{
	Name: "ctx_execute",
	Desc: "Example: `ctx_execute({language:\"shell\",code:\"git log --oneline -5\"})`. Required: language, code.\n" +
		"Write code that prints only the answer, not the raw data. Runs code on the host as the user, in the project directory (javascript, typescript, python, shell, ruby, go, rust, php, perl, r, elixir or csharp); only what the code prints comes back. For a large file, set `file` to its local path: the code gets it in the CTX_FILE environment variable. Set `intent` when output may be large: the matching sections come back and the full output is indexed for ctx_search. `timeoutMs` defaults to and caps at 600000; then the whole process tree is killed.",
	Fields: []field{
		{Name: "language", Kind: kindString, Required: true, Enum: languageNames()},
		{Name: "code", Kind: kindString, Required: true, MinLen: 1},
		{Name: "file", Kind: kindString},
		{Name: "intent", Kind: kindString},
		{Name: "timeoutMs", Kind: kindInt, Gt0: true, Max: execTimeoutMS},
		{Name: "background", Kind: kindBool},
		{Name: "summary", Kind: kindBool},
	},
}

func languageNames() []string {
	out := make([]string, len(executor.Languages))
	for i, l := range executor.Languages {
		out[i] = string(l)
	}
	return out
}

// execAnnotations are the TS #846 hints of ctx_execute.
var execAnnotations = &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: new(true), IdempotentHint: false, OpenWorldHint: new(true)}

func registerExecute(s *mcp.Server, d *Deps) {
	s.AddTool(&mcp.Tool{
		Name:        executeSpec.Name,
		Title:       "Run code (executes the supplied code)",
		Description: executeSpec.Desc,
		Annotations: execAnnotations,
		InputSchema: executeSpec.inputSchema(),
	}, func(ctx context.Context, req *mcp.CallToolRequest) (res *mcp.CallToolResult, _ error) {
		var raw int64
		var unmeasured bool
		defer func() { d.Stats.RecordExec(d, "ctx_execute", callID(req), raw, res, unmeasured) }()
		return executeTool(ctx, d, req.Params.Arguments, callRootsOf(req), &raw, &unmeasured), nil
	})
}

// executeTool is U:tools/execute.ts:113-170 on cmgo's executor. cr is the
// call's host roots state; raw and unmeasured feed tool_stats.
func executeTool(ctx context.Context, d *Deps, rawArgs []byte, cr callRoots, raw *int64, unmeasured *bool) *mcp.CallToolResult {
	a, line := executeSpec.check(rawArgs)
	if line != "" {
		return reply(line, true)
	}
	lang := executor.Language(a["language"].(string))
	code := a["code"].(string)
	file, _ := a["file"].(string)
	intent, _ := a["intent"].(string)
	background, _ := a["background"].(bool)
	summary, _ := a["summary"].(bool)
	timeoutMS := int64(execTimeoutMS)
	if ms, ok := a["timeoutMs"].(int64); ok {
		timeoutMS = ms
	} else if background { // no bound unless the caller sets one
		timeoutMS = 0
	}

	// Deny checks run before anything (PR 1, H10): the path, then the code.
	ctxFile := ""
	if strings.TrimSpace(file) != "" { // a blank file is absent, as a blank search source is
		if _, ask, err := d.checkPath(file, cr); ask != nil {
			return ask
		} else if errors.Is(err, security.ErrOutside) {
			return reply(outsideRootLine(file, d.rootDir()), true)
		} else if err != nil {
			return reply(err.Error(), true)
		}
		ctxFile = file
		if !filepath.IsAbs(file) {
			ctxFile = filepath.Join(d.Cfg.ProjectDir, file)
		}
	}
	if denied := denyCode(d, lang, code); denied != "" {
		return reply(denied, true)
	}

	r, err := d.Exec.Run(ctx, executor.Request{Language: lang, Code: code, Timeout: time.Duration(timeoutMS) * time.Millisecond, Background: background, CtxFile: ctxFile})
	switch {
	case errors.Is(err, executor.ErrNoRuntime):
		return reply("No "+string(lang)+" runtime on PATH. Fix: install it or pick another language.", true)
	case ctx.Err() != nil:
		return reply(cancelledLine, true)
	case err != nil:
		return reply("Failed to start the process: "+err.Error()+". Fix: check the command and PATH.", true)
	case r.Backgrounded:
		return reply("started in background, pid "+strconv.Itoa(r.Pid), false)
	}
	*raw = int64(len(r.Stdout)+len(r.Stderr)) + r.SandboxBytes
	*unmeasured = !r.Measured
	if ctxFile != "" && !r.Measured { // a measured run's counters already count what it read of the file
		if fi, err := os.Stat(ctxFile); err == nil {
			*raw += fi.Size()
		}
	}
	if r.TimedOut {
		return reply("Timed out after "+strconv.FormatInt(timeoutMS, 10)+timeoutFix, true)
	}
	return finishExecute(d, lang, code, intent, summary, r)
}

// outsideRootLine is v2's OUTSIDE_ROOT line for a path outside every allowed
// root (upstream index spec §2.3, Q49). p is the path as given.
func outsideRootLine(p, root string) string {
	return "Path " + p + " is outside the project and the folders added to this session. Fix: use a path inside " + root +
		", or add its folder to the session (Claude Code /add-dir, Codex --add-dir)."
}

// denyCode is the deny-only firewall check on code (S:1745-1751). It returns
// the refusal text, or "".
func denyCode(d *Deps, lang executor.Language, code string) string {
	blocked, cmd, pattern := d.Policy.CheckCodeMatch(string(lang), code)
	switch {
	case !blocked:
		return ""
	case cmd == "":
		return security.BlockedMessage(pattern)
	default:
		return security.EmbeddedBlockedMessage(cmd, pattern)
	}
}

// finishExecute is U:execute.ts:139-170: the direct reply when it fits and no
// intent is set, else the output indexed and whole chunks picked.
func finishExecute(d *Deps, lang executor.Language, code, intent string, summary bool, r executor.Result) *mcp.CallToolResult {
	stdout := strings.ToValidUTF8(r.Stdout, "�")
	stderr := strings.ToValidUTF8(r.Stderr, "�")
	isError := r.ExitCode != 0 && !(lang == executor.Shell && r.ExitCode == 1 && stderr == "")
	combined := stdout
	if r.ExitCode != 0 {
		combined += stderr
	}
	if r.Held {
		combined += "\n" + holdNote + "\n"
	}
	head := headLine(r.ExitCode, len(combined))
	if r.Signal != "" {
		isError = true
		head = signalLine(r.Signal)
	}
	echo := ""
	if summary {
		echo = "```" + string(lang) + "\n" + code + "\n```\n"
	}
	fits := len(head)+1+len(echo)+len(combined) <= outputCap
	if intent == "" && fits {
		if r.ExitCode == 0 && !summary && combined != "" {
			return reply(combined, isError)
		}
		return reply(head+"\n"+echo+combined, isError)
	}
	label := execLabel(code)
	more := moreLine(intent, label)
	budget := execPreviewBytes
	if fits {
		budget = outputCap
	}
	budget -= len(head) + 2 + len(more)
	res, err := d.Store.Index(d.key(), label, store.ChunkSpans(combined, store.OutputChunkBytes))
	if err != nil {
		return reply("Index error: "+err.Error(), true)
	}
	chunks, err := d.Store.SourceChunks(res.SourceID)
	if err != nil {
		return reply("Index error: "+err.Error(), true)
	}
	scores, err := d.Store.RankChunks(res.SourceID, intent)
	if err != nil {
		return reply("Index error: "+err.Error(), true)
	}
	text, skipped := pickChunks(chunks, scores, budget)
	out := head + "\n" + text
	if skipped {
		out += "\n" + more
	}
	return reply(out, isError)
}

// headLine is "exit <code> · <n> B".
func headLine(exitCode, n int) string {
	return "exit " + strconv.Itoa(exitCode) + " · " + strconv.Itoa(n) + " B"
}

// signalLine is v2's KILLED_BY_SIGNAL line (U:contracts/errors.ts:26).
func signalLine(sig string) string {
	return "Killed by signal " + sig + ": the process started and the signal ended it. Fix: check what sent " + sig +
		" (the command itself, a memory limit or a timeout tool); the command and PATH are fine."
}

// execLabel is "ctx_execute:" + the code's first line, cut to 80 code points.
func execLabel(code string) string {
	first, _, _ := strings.Cut(code, "\n")
	label := []rune("ctx_execute:" + first)
	return string(label[:min(len(label), labelMaxChars)])
}

// moreLine is U:index/select.ts moreLine: the call that reads the rest; an
// intent over 256 B is not echoed.
func moreLine(intent, label string) string {
	q := "..."
	if len(intent) <= echoMaxBytes {
		q = string(hookio.QuoteString(intent))
	}
	return "ctx_search({queries:[" + q + "], source:" + string(hookio.QuoteString(label)) + "})"
}

// pickChunks is v2's select (U:index/select.ts:37-61): chunks by score, ties to
// the later chunk; each costs its bytes plus 1 after the first; a chunk that
// does not fit is skipped. The picked chunks are joined in rowid order with
// "\n", after one trailing "\n" is dropped from each (v2's chunks carry none),
// so spans that end at a line end join back to the original text. A chunk
// that does not end in "\n" is a long line cut by ChunkSpans: the next chunk
// follows it with no separator (joinSpans).
func pickChunks(chunks []store.StoredChunk, scores map[int64]float64, budget int) (string, bool) {
	order := make([]int, len(chunks))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		sa, sb := scores[chunks[a].ID], scores[chunks[b].ID]
		switch {
		case sa > sb:
			return -1
		case sa < sb:
			return 1
		}
		return b - a
	})
	picked := make([]bool, len(chunks))
	used, n, skipped := 0, 0, false
	for _, i := range order {
		cost := len(strings.TrimSuffix(chunks[i].Content, "\n"))
		if n > 0 {
			cost++
		}
		if used+cost > budget {
			skipped = true
			continue
		}
		picked[i] = true
		used += cost
		n++
	}
	spans := make([]span, 0, n)
	for i, c := range chunks {
		if picked[i] {
			spans = append(spans, span{id: c.ID, text: strings.TrimSuffix(c.Content, "\n"), cut: !strings.HasSuffix(c.Content, "\n")})
		}
	}
	return joinSpans(spans), skipped
}
