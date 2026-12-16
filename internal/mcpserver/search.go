package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/lang315/context-mode-go/internal/memory"
	"github.com/lang315/context-mode-go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	searchSnippetMax = 1500      // S:2750
	searchOutputCap  = 40 * 1024 // S:2672
)

// searchSpec is ctx_search in 2a: today's parameters under a strict schema and
// a short v2-style description (upstream surface spec §2.1); 2b replaces both.
var searchSpec = toolSpec{
	Name: "ctx_search",
	Desc: "Example: `ctx_search({queries:[\"auth middleware\"]})`. Required: queries.\n" +
		"Searches content indexed by ctx_execute, ctx_batch and ctx_index, and earlier large Bash output, in this project. Pass several queries in one call. Set `source` to search one source, or `sort` to `timeline` for the session history in time order.",
	Fields: []field{
		{Name: "queries", Kind: kindStrings, Required: true},
		{Name: "limit", Kind: kindInt, Gt0: true},
		{Name: "source", Kind: kindString},
		{Name: "contentType", Kind: kindString, Enum: []string{"code", "prose"}},
		{Name: "sort", Kind: kindString, Enum: []string{"relevance", "timeline"}},
	},
}

// sessionEventsSource is the source the directive's <session_search> block
// names. cmgo answers it from the events table, not an indexed dump (spec §3.1).
const sessionEventsSource = "session-events"

const emptyKBMessage = "Knowledge base is empty — no content has been indexed yet.\n\n" +
	"ctx_search is a follow-up tool that queries previously indexed content. " +
	"To gather and index content first, use:\n" +
	"  • ctx_batch_execute(commands, queries) — run commands, auto-index output, and search in one call\n" +
	"  • ctx_fetch_and_index(url) — fetch a URL, index it, then search with ctx_search\n" +
	"  • ctx_index(content, source) — manually index text content\n\n" +
	"After indexing, ctx_search becomes available for follow-up queries."

func registerSearch(s *mcp.Server, d *Deps) {
	guard := &floodGuard{} // one server per process, so this is process-wide
	s.AddTool(&mcp.Tool{
		Name:        "ctx_search",
		Title:       "Search Indexed Content",
		Description: searchSpec.Desc,
		InputSchema: searchSpec.inputSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: new(bool), OpenWorldHint: new(bool)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res := searchTool(d, guard, req.Params.Arguments)
		d.Stats.Record(d, "ctx_search", 0, res)
		return res, nil
	})
}

type searchArgs struct {
	queries     []string
	limit       float64
	source      string
	contentType store.ContentType
	sort        string
}

// parseSearchArgs checks raw against searchSpec; line is the strict error.
func parseSearchArgs(raw json.RawMessage) (sa searchArgs, line string) {
	a, line := searchSpec.check(raw)
	if line != "" {
		return sa, line
	}
	sa = searchArgs{limit: 3, sort: "relevance"}
	sa.queries, _ = a["queries"].([]string)
	if n, ok := a["limit"].(int64); ok {
		sa.limit = float64(n)
	}
	sa.source, _ = a["source"].(string)
	if ct, ok := a["contentType"].(string); ok {
		sa.contentType = store.ContentType(ct)
	}
	if so, ok := a["sort"].(string); ok {
		sa.sort = so
	}
	return sa, ""
}

// searchTool is the ctx_search handler (S:2592-2805). Relevance mode reads
// the content store; timeline mode merges it with session events and
// auto-memory. The session-events source reads only session events.
func searchTool(d *Deps, guard *floodGuard, raw json.RawMessage) *mcp.CallToolResult {
	sa, line := parseSearchArgs(raw)
	if line != "" {
		return reply(line, true)
	}
	project := d.Cfg.ProjectKey
	if sa.sort != "timeline" && sa.source != sessionEventsSource {
		n, err := d.Store.ChunkCount(project)
		if err != nil {
			return reply("Search error: "+err.Error(), true)
		}
		if n == 0 {
			return reply(emptyKBMessage, true)
		}
	}
	if len(sa.queries) == 0 {
		return reply("Error: provide query or queries.", true)
	}

	now := d.Now()
	flood := guard.record(now)
	if flood.blocked {
		return reply(fmt.Sprintf("BLOCKED: %d search calls in %ds. "+
			"You're flooding context. STOP making individual search calls. "+
			"Use ctx_batch_execute(commands, queries) for your next research step.",
			flood.count, int(math.Round(now.Sub(flood.windowStart).Seconds()))), true)
	}
	effectiveLimit := 1
	if !flood.softCapped {
		effectiveLimit = int(math.Min(sa.limit, 2)) // JS slice(0, 1.5) keeps 1
	}

	opts := store.SearchOpts{Project: project, Source: sa.source, ContentType: sa.contentType, Limit: effectiveLimit, Mode: sa.sort}
	totalSize := 0
	var sections []string
	for _, q := range sa.queries {
		if totalSize > searchOutputCap {
			sections = append(sections, "## "+q+"\n(output cap reached)\n")
			continue
		}
		var hits []searchHit
		if effectiveLimit > 0 { // TS slice(0, <=0) is empty; the store would default to 3
			var err error
			if hits, err = searchHits(d, q, sa, opts); err != nil {
				return reply("Search error: "+err.Error(), true)
			}
		}
		if len(hits) == 0 {
			sections = append(sections, "## "+q+"\nNo results found.")
			continue
		}
		parts := make([]string, len(hits))
		for i, r := range hits {
			ts := ""
			if !r.at.IsZero() {
				ts = " | " + r.at.UTC().Format("2006-01-02 15:04")
			}
			parts[i] = fmt.Sprintf("--- [%s%s | %s] ---\n### %s\n\n%s",
				r.origin, ts, r.source, r.title, store.ExtractSnippet(r.content, q, searchSnippetMax, r.highlighted))
		}
		formatted := strings.Join(parts, "\n\n")
		sections = append(sections, "## "+q+"\n\n"+formatted)
		totalSize += jsLen(formatted)
	}
	output := strings.Join(sections, "\n\n---\n\n")

	if flood.count >= searchSoftCapAt {
		output += fmt.Sprintf("\n\n⚠ search call #%d/%d in this window. "+
			"Results limited to %d/query. %d call(s) remaining before block. "+
			`Batch queries: ctx_search(queries: ["q1","q2","q3"]) or use ctx_batch_execute.`,
			flood.count, searchBlockAfter, effectiveLimit, max(0, searchBlockAfter-flood.count))
	} else {
		output += fmt.Sprintf("\n\n> Throttle: call #%d/%d in this window. "+
			"%d call(s) before soft cap. "+
			"Prefer ctx_search(queries: [...]) array form for multi-query workloads — it counts as a single call.",
			flood.count, searchBlockAfter, max(0, searchSoftCapAt-flood.count))
	}
	// TS S:2785 falls back to "No results found. Indexed sources: …" when the
	// output is blank; the throttle line above makes that unreachable.
	return reply(output, false)
}

// searchHit is one formatted ctx_search result from any source (S:2739-2756).
type searchHit struct {
	origin, source, title, content, highlighted string
	at                                          time.Time
}

// searchHits runs one query. Source session-events returns the project's
// newest opts.Limit matching session events, newest first, in either mode.
// Relevance mode returns the content store's ranked results. Timeline mode (spec §3.2) takes the newest opts.Limit
// matches from the content store, the project's session events (all
// sessions) and, without a source filter, auto-memory; keeps the newest
// opts.Limit overall and returns them oldest first. TS kept the oldest.
func searchHits(d *Deps, q string, sa searchArgs, opts store.SearchOpts) ([]searchHit, error) {
	if sa.source == sessionEventsSource {
		evs, err := d.Store.SessionEventsForSearch(d.Cfg.ProjectKey, q, "", opts.Limit)
		if err != nil {
			return nil, err
		}
		hits := make([]searchHit, len(evs))
		for i, e := range evs {
			at, _ := time.Parse("2006-01-02 15:04:05", e.CreatedAt)
			hits[i] = searchHit{"prior-session", e.Category, "[" + e.Category + "] " + e.Type, e.Data, "", at}
		}
		return hits, nil
	}
	res, err := d.Store.SearchWithFallback(q, opts)
	if err != nil {
		return nil, err
	}
	var hits []searchHit
	for _, r := range res { // timeline mode returns these oldest first
		hits = append(hits, searchHit{"current-session", r.Source, r.Title, r.Content, r.Highlighted, r.IndexedAt})
	}
	if sa.sort != "timeline" {
		return hits, nil
	}
	evs, err := d.Store.SessionEventsForSearch(d.Cfg.ProjectKey, q, sa.source, opts.Limit)
	if err != nil {
		return nil, err
	}
	for _, e := range slices.Backward(evs) { // newest first from the store
		at, _ := time.Parse("2006-01-02 15:04:05", e.CreatedAt)
		// TS labels every session event prior-session, the current session's too (unified.ts:130).
		hits = append(hits, searchHit{"prior-session", "prior-session", "[" + e.Category + "] " + e.Type, e.Data, "", at})
	}
	if sa.source == "" {
		// Claude Code names its memory dir after the project dir as given, so ProjectDir, not ProjectKey.
		for _, m := range memory.SearchAutoMemory(q, opts.Limit, d.Cfg.ProjectDir, d.Cfg.ClaudeDir) {
			hits = append(hits, searchHit{"auto-memory", m.Source, m.Title, m.Content, "", m.Timestamp})
		}
	}
	// Stable: equal times (second resolution) keep source order, then id order.
	slices.SortStableFunc(hits, func(a, b searchHit) int { return a.at.Compare(b.at) })
	return hits[max(0, len(hits)-opts.Limit):], nil
}
