package mcpserver

import (
	"context"
	"time"

	"github.com/lang315/context-mode-go/internal/stats"
	"github.com/lang315/context-mode-go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// statsSpec takes no arguments (upstream surface spec §2.1: cmgo's text in v2's style).
var statsSpec = toolSpec{
	Name: "ctx_stats",
	Desc: "Example: `ctx_stats({})`. Required: none.\n" +
		"Reports the bytes cmgo kept out of the conversation: this session, per tool, session memory, this project and lifetime. Show the report to the user unchanged. Use it when the user asks what it saved.",
}

// registerStats registers ctx_stats (stats spec §2). version is cmgo's, for
// the report's last line.
func registerStats(s *mcp.Server, d *Deps, version string) {
	s.AddTool(&mcp.Tool{
		Name:        "ctx_stats",
		Title:       "Session Statistics",
		Description: statsSpec.Desc,
		InputSchema: statsSpec.inputSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(bool), IdempotentHint: true, OpenWorldHint: new(bool)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if _, line := statsSpec.check(req.Params.Arguments); line != "" {
			res := reply(line, true)
			d.Stats.Record(d, statsSpec.Name, callID(req), 0, res)
			return res, nil
		}
		d.Stats.Flush(statsFlushWait) // the report sees the calls made before it
		res := statsTool(d, version)
		d.Stats.Record(d, "ctx_stats", callID(req), 0, res)
		return res, nil
	})
}

func statsTool(d *Deps, version string) *mcp.CallToolResult {
	q := store.StatsQuery{Project: d.Cfg.ProjectKey}
	if d.Stats != nil {
		q.ServerID, q.CCPID = d.Stats.ServerID, d.Stats.CCPID
	}
	snap, err := d.Store.Stats(q)
	if err != nil {
		return ErrorResult("Stats error: %v", err)
	}
	return TextResult(stats.Format(statsReport(snap, d.Now(), version)), false)
}

// statsReport maps the store snapshot onto the renderer's input.
func statsReport(s store.StatsSnapshot, now time.Time, version string) stats.Report {
	r := stats.Report{
		Version:             version,
		Now:                 now,
		SessionLinked:       s.SessionLinked,
		SessionStart:        sqliteUTC(s.SessionStart),
		Raw:                 s.Raw,
		Redirects:           s.Redirects,
		RedirectBytes:       s.RedirectBytes,
		Events:              s.Events,
		Compactions:         s.Compactions,
		ProjectSources:      s.ProjectSources,
		ProjectContentBytes: s.ProjectContentBytes,
		ProjectSessions:     s.ProjectSessions,
		ProjectEvents:       s.ProjectEvents,
		LifetimeKept:        s.LifetimeKept,
		LifetimeUnmeasured:  s.LifetimeUnmeasured,
		LifetimeSessions:    s.LifetimeSessions,
		LifetimeSince:       sqliteUTC(s.LifetimeSince),
	}
	for _, t := range s.Tools {
		r.Tools = append(r.Tools, stats.ToolRow{Tool: t.Tool, Calls: t.Calls, Returned: t.BytesReturned, Kept: t.BytesKept, Unmeasured: t.Unmeasured})
	}
	for _, a := range s.Agents {
		r.Agents = append(r.Agents, stats.AgentRow{Name: a.Type, Calls: a.Calls, Kept: a.Kept, Returned: a.Returned})
	}
	for name, n := range s.Categories {
		r.Categories = append(r.Categories, stats.Category{Name: name, Count: n})
	}
	return r
}

// sqliteUTC parses a datetime('now') value; "" or a bad value gives the zero time.
func sqliteUTC(s string) time.Time {
	t, _ := time.Parse("2006-01-02 15:04:05", s)
	return t
}
