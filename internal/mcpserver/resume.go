package mcpserver

import (
	"context"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lang315/context-mode-go/internal/state"
)

// resumeSpec is ctx_resume (PR 4 spec §5): the state block on demand, or one
// event by seq.
var resumeSpec = toolSpec{
	Name: "ctx_resume",
	Desc: "Example: `ctx_resume({})`. Required: none.\n" +
		"Returns a summary of up to 2 KB for this session: the last task and user request, files changed, open errors, and search terms for ctx_search. A large row is shown as a pointer line instead of its full text; call `ctx_resume(seq: N)` with that line's number to read the full row. Call it with no `seq` to get the state block on demand. Use it after the conversation was compacted or resumed, before you repeat earlier work.",
	Fields: []field{
		{Name: "session", Kind: kindString},
		{Name: "seq", Kind: kindInt, Gt0: true},
	},
}

func registerResume(s *mcp.Server, d *Deps) {
	s.AddTool(&mcp.Tool{
		Name:        resumeSpec.Name,
		Title:       "Resume Session State",
		Description: resumeSpec.Desc,
		InputSchema: resumeSpec.inputSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: new(bool), OpenWorldHint: new(bool)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res := resumeTool(d, req.Params.Arguments)
		d.Stats.Record(d, "ctx_resume", callID(req), 0, res)
		return res, nil
	})
}

// resumeTool reads only this project's rows of the session (spec §2), so a
// session or seq of another project gets the same reply as a missing one.
func resumeTool(d *Deps, raw []byte) *mcp.CallToolResult {
	a, line := resumeSpec.check(raw)
	if line != "" {
		return reply(line, true)
	}
	session, _ := a["session"].(string)
	if strings.TrimSpace(session) == "" {
		session = d.session()
	}
	if session == "" {
		return reply("ctx_resume: no session id — pass session or call from an active session.", true)
	}
	if seq, ok := a["seq"].(int64); ok {
		data, found, err := d.Store.EventData(d.Cfg.ProjectKey, session, seq)
		if err != nil {
			return reply("ctx_resume: "+err.Error(), true)
		}
		if !found {
			return reply("ctx_resume: no row at seq "+strconv.FormatInt(seq, 10)+" for this session.", true)
		}
		return TextResult(data, false) // whole: at most store.MaxEventData, over outputCap
	}
	in, err := d.Store.StateInput(d.Cfg.ProjectKey, session)
	if err != nil {
		return reply("ctx_resume: "+err.Error(), true)
	}
	if in.Empty() {
		return reply("ctx_resume: no journal rows for this session yet.", false)
	}
	return reply(state.Render(in, "", state.CmgoMoreTail), false)
}
