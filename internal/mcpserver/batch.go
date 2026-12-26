package mcpserver

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/lang315/context-mode-go/internal/executor"
	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/security"
	"github.com/lang315/context-mode-go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// batchDeadline is the one deadline of a whole ctx_batch call (v2
// EXEC_TIMEOUT_MS). A package var so tests can shorten it.
var batchDeadline = execTimeoutMS * time.Millisecond

// batchSearchLimit is v2's SEARCH_PAGE_SIZE: hits looked at per query.
const batchSearchLimit = 20

var batchSpec = toolSpec{
	Name: "ctx_batch",
	Desc: "Example: `ctx_batch({commands:[\"git log --oneline -5\"],queries:[\"recent changes\"]})`. Required: commands, queries.\n" +
		"Runs several shell commands, then answers several search queries over their combined output, in one call. Use it to collect facts from more than one command at once, for example test results plus recent commits, when you need specific answers rather than the full text. Returns the matching sections and a one-line footer.",
	Fields: []field{
		{Name: "commands", Kind: kindStrings, Required: true, MinLen: 1, ItemMin: 1},
		{Name: "queries", Kind: kindStrings, Required: true, MinLen: 1, ItemMin: 1},
	},
}

func registerBatch(s *mcp.Server, d *Deps) {
	s.AddTool(&mcp.Tool{
		Name:        batchSpec.Name,
		Title:       "Batch Execute & Search",
		Description: batchSpec.Desc,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(true), OpenWorldHint: new(true)},
		InputSchema: batchSpec.inputSchema(),
	}, func(ctx context.Context, req *mcp.CallToolRequest) (res *mcp.CallToolResult, _ error) {
		var raw int64
		defer func() { d.Stats.Record(d, "ctx_batch", callID(req), raw, res) }()
		res, raw = batchTool(ctx, d, req.Params.Arguments)
		return res, nil
	})
}

// batchBlock is one command's indexed text: "$ <command>\n" and its output,
// or the error line that stopped the batch.
type batchBlock struct {
	head, text string
	exitCode   int
	stop       string // the error line, "" when the command ran
}

// batchTool is U:tools/batch.ts:96-285 on cmgo's executor, store and search.
// It also returns the commands' output bytes (stats spec §1.3).
func batchTool(ctx context.Context, d *Deps, rawArgs []byte) (*mcp.CallToolResult, int64) {
	a, line := batchSpec.check(rawArgs)
	if line != "" {
		return reply(line, true), 0
	}
	commands, queries := a["commands"].([]string), a["queries"].([]string)
	for _, c := range commands {
		if blocked, pattern := d.Policy.CheckCommand(c); blocked {
			return reply(security.BlockedMessage(pattern), true), 0
		}
	}
	blocks, raw := runBatch(ctx, d.Exec, commands)

	var chunks []store.Chunk
	var heads []int     // the bytes of each chunk that belong to its block's head
	var blockEnd []bool // whether each chunk is the last of its block
	for _, b := range blocks {
		remaining := len(b.head) // the head may be longer than a chunk
		spans := store.ChunkSpans(b.text, store.OutputChunkBytes)
		for i, c := range spans {
			chunks = append(chunks, c)
			n := min(remaining, len(c.Content))
			heads = append(heads, n)
			blockEnd = append(blockEnd, i == len(spans)-1)
			remaining -= n
		}
	}
	res, err := d.Store.IndexSerial(d.key(), "ctx_batch:", chunks)
	if err != nil {
		return reply("Index error: "+err.Error(), true), raw
	}
	label := res.Label
	stored, err := d.Store.SourceChunks(res.SourceID)
	if err != nil {
		return reply("Index error: "+err.Error(), true), raw
	}
	// The marker is indexed but not shown (U:batch.ts shown()); a piece drops one
	// trailing newline, as v2's chunks carry none.
	shown, rawText := map[int64]span{}, map[int64]span{}
	for i, c := range stored {
		text := c.Content
		if i < len(heads) {
			text = text[heads[i]:]
		}
		// Only a chunk cut inside a block continues in the next one.
		cut := !strings.HasSuffix(c.Content, "\n") && !(i < len(blockEnd) && blockEnd[i])
		shown[c.ID] = span{c.ID, strings.TrimSuffix(text, "\n"), cut}
		rawText[c.ID] = span{c.ID, strings.TrimSuffix(c.Content, "\n"), cut}
	}

	// Non-zero exits, the ones before the last command by position, then the
	// commands a stop left unrun, so no hits on their output is not read as "ran,
	// found nothing" (U:tools/batch.ts:261-267).
	var notices []string
	for i, b := range blocks {
		if b.stop != "" || b.exitCode == 0 {
			continue
		}
		l := "exit " + strconv.Itoa(b.exitCode)
		if i < len(blocks)-1 {
			l += " (command " + strconv.Itoa(i+1) + ")"
		}
		notices = append(notices, l)
	}
	switch n := len(commands); n - len(blocks) {
	case 0:
	case 1:
		notices = append(notices, "Not run: command "+strconv.Itoa(n)+".")
	default:
		notices = append(notices, "Not run: commands "+strconv.Itoa(len(blocks)+1)+" to "+strconv.Itoa(n)+".")
	}
	if stop := blocks[len(blocks)-1].stop; stop != "" {
		notices = append(notices, stop)
	}
	footer := "more: ctx_search({queries:[...], source:" + string(hookio.QuoteString(label)) + "})"
	fixed := len(footer)
	for _, l := range notices {
		fixed += len(l) + 1
	}
	share := (outputCap - fixed) / len(queries)
	sections, seen, err := answerQueries(d, label, queries, share, shown)
	if err != nil {
		return reply("Search error: "+err.Error(), true), raw
	}

	var unseen []span
	unseenBytes := 0
	for _, c := range stored {
		if shown[c.ID].text != "" && !seen[c.ID] {
			unseen = append(unseen, rawText[c.ID])
			unseenBytes += len(rawText[c.ID].text) + 1
		}
	}
	lines := append(notices, sections...)
	switch {
	case len(unseen) == 0:
	case unseenBytes <= len(footer)+1:
		lines = append(lines, joinSpans(unseen))
	default:
		lines = append(lines, footer)
	}
	return reply(strings.Join(lines, "\n"), false), raw
}

// runBatch runs the commands one at a time under one deadline. A command that
// times out, cannot start or is cancelled stops the batch; its block is the
// head plus the error line. One a signal ends stops it too and keeps its output.
func runBatch(ctx context.Context, ex *executor.Executor, commands []string) ([]batchBlock, int64) {
	deadline := time.Now().Add(batchDeadline)
	timeout := "Timed out after " + strconv.FormatInt(batchDeadline.Milliseconds(), 10) + timeoutFix
	var blocks []batchBlock
	var raw int64
	for _, c := range commands {
		b := batchBlock{head: "$ " + c + "\n"}
		left := time.Until(deadline)
		var r executor.Result
		var err error
		if left > 0 { // the executor treats 0 as "no timer"
			r, err = ex.Run(ctx, executor.Request{Language: executor.Shell, Code: c, Timeout: left})
		}
		switch {
		case left <= 0 || err == nil && r.TimedOut:
			b.stop = timeout
		case ctx.Err() != nil:
			b.stop = cancelledLine
		case err != nil:
			b.stop = "Failed to start the process: " + err.Error() + ". Fix: check the command and PATH."
		}
		if b.stop != "" {
			b.text = b.head + b.stop
			blocks = append(blocks, b)
			break
		}
		out := strings.ToValidUTF8(r.Stdout, "�")
		raw += int64(len(r.Stdout))
		if r.ExitCode != 0 {
			out += strings.ToValidUTF8(r.Stderr, "�")
			raw += int64(len(r.Stderr))
		}
		b.text, b.exitCode = b.head+out, r.ExitCode
		if r.Signal != "" {
			b.stop = signalLine(r.Signal)
		}
		blocks = append(blocks, b)
		if b.stop != "" {
			break
		}
	}
	return blocks, raw
}

// answerQueries is U:batch.ts:191-220: per query, this batch's own source
// first, else the current session (worktree when the session is unknown,
// decision 4); whole own chunks, a snippet for another source's hit; a chunk
// already shown is not repeated.
func answerQueries(d *Deps, label string, queries []string, share int, own map[int64]span) ([]string, map[int64]bool, error) {
	k := d.key()
	denied, err := d.deniedSources(k.Project)
	if err != nil {
		return nil, nil, err
	}
	wide := store.SearchOpts{Project: k.Project, Worktree: k.Worktree, Session: k.Session, Scope: "session", Limit: batchSearchLimit,
		Exclude: slices.Collect(maps.Keys(denied))}
	if k.Session == "" {
		wide.Scope = "worktree"
	}
	seen := map[int64]bool{}
	var lines []string
	for qi, q := range queries {
		mine := wide
		mine.Source, mine.SourceExact = label, true
		hits, err := d.Store.SearchWithFallback(q, mine)
		if err != nil {
			return nil, nil, err
		}
		if len(hits) == 0 {
			if hits, err = d.Store.SearchWithFallback(q, wide); err != nil {
				return nil, nil, err
			}
		}
		head := "## " + q
		if len(q) > echoMaxBytes {
			head = "## query " + strconv.Itoa(qi+1)
		}
		used := len(head) + 1
		var body []span
		for _, h := range hits {
			if seen[h.ChunkID] {
				continue
			}
			sp, ok := own[h.ChunkID]
			if !ok {
				sp = span{id: h.ChunkID, text: d.Store.Snippet(h.Content, q, store.SnippetMaxBytes)}
			}
			if sp.text == "" { // a block with no output: its marker only
				seen[h.ChunkID] = true
				continue
			}
			cost := len(sp.text) + 1
			if used+cost > share {
				continue
			}
			seen[h.ChunkID] = true
			body = append(body, sp)
			used += cost
		}
		text := ""
		switch {
		case len(hits) == 0:
			text = "No hits."
		case len(body) == 0:
			text = "No new section."
		default:
			text = joinSpans(body)
		}
		lines = append(lines, head, text)
	}
	return lines, seen, nil
}

// jsLen is JS String.length (UTF-16 code units), used where TS sizes text.
func jsLen(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}
