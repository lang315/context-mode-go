package mcpserver

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// purgeSpec is ctx_purge: one session, one source or the project
// (upstream surface spec §2.5, §3.2).
var purgeSpec = toolSpec{
	Name: "ctx_purge",
	Desc: "Example: `ctx_purge({project:true,confirm:true})`. Required: confirm, and one of session, source or project.\n" +
		"Deletes stored data: one session, one indexed source, or everything stored for this project. This cannot be undone. Use it only when the user asks to forget or reset data. Requires confirm: true.",
	Fields: []field{
		{Name: "confirm", Kind: kindBool},
		{Name: "session", Kind: kindString},
		{Name: "source", Kind: kindString},
		{Name: "project", Kind: kindBool},
	},
}

// registerPurge registers ctx_purge over cmgo's single DB.
func registerPurge(s *mcp.Server, d *Deps) {
	s.AddTool(&mcp.Tool{
		Name:        purgeSpec.Name,
		Title:       "Purge Knowledge Base",
		Description: purgeSpec.Desc,
		InputSchema: purgeSpec.inputSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: new(true), IdempotentHint: true, OpenWorldHint: new(bool)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// Calls still queued would be written after the purge and leave stats
		// rows of a purged project behind. ctx_purge itself is not recorded
		// (stats spec §1.3): a purge must not leave a fresh row.
		d.Stats.Flush(statsFlushWait)
		return purgeTool(d, req.Params.Arguments), nil
	})
}

// purgeTool counts scopes first, then checks confirm (U:tools/purge.ts:76-79,
// spec §2.5: cmgo's cancel text when confirm is not true).
func purgeTool(d *Deps, raw []byte) *mcp.CallToolResult {
	a, line := purgeSpec.check(raw)
	if line != "" {
		return reply(line, true)
	}
	session, hasSession := a["session"].(string)
	source, hasSource := a["source"].(string)
	project, _ := a["project"].(bool)
	scopes := 0
	for _, on := range []bool{hasSession, hasSource, project} {
		if on {
			scopes++
		}
	}
	switch {
	case scopes == 0:
		return reply("ctx_purge: pick one scope — session, source, or project.", true)
	case scopes > 1:
		return reply("ctx_purge: pick only one scope — session, source, or project.", true)
	}
	if confirm, _ := a["confirm"].(bool); !confirm {
		return reply("Purge cancelled. Pass confirm: true to proceed.", false)
	}
	scope := "project"
	var rows int64
	switch {
	case hasSession:
		scope = "session"
		n, err := d.Store.PurgeSession(session, d.Cfg.ProjectKey)
		if err != nil {
			return reply("Purge error: "+err.Error(), true)
		}
		rows = n
	case hasSource:
		// The label the source names in every worktree, or the one source a handle names (U:tools/purge.ts:52-62).
		scope = "source"
		n, err := d.Store.PurgeSource(d.Cfg.ProjectKey, source)
		if err != nil {
			return reply("Purge error: "+err.Error(), true)
		}
		rows = n
	default:
		sources, sessions, stats, err := d.Store.PurgeProject(d.Cfg.ProjectKey)
		if err != nil {
			return reply("Purge error: "+err.Error(), true)
		}
		rows = sources + sessions + stats
	}
	return reply("ctx_purge: deleted "+strconv.FormatInt(rows, 10)+" rows (scope: "+scope+"). This cannot be undone.", false)
}
