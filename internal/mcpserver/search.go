package mcpserver

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lang315/context-mode-go/internal/hookio"
	"github.com/lang315/context-mode-go/internal/memory"
	"github.com/lang315/context-mode-go/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	leanHits          = 3    // LEAN_HITS: hits shown when the top hit holds every query word
	smallSourceShare  = 0.5  // SMALL_SOURCE_SHARE
	searchReplyHits   = 5    // SEARCH_REPLY_HITS: hits per query in a relevance reply
	searchPageSize    = 20   // SEARCH_PAGE_SIZE: rows of a timeline page
	labelPageBytes    = 8192 // LABEL_PAGE_BYTES: one page of a label in the source card
	labelPreviewBytes = 32   // LABEL_PREVIEW_BYTES
	orderedLineBack   = 512  // ORDERED_LINE_BACK: an ordered-read page ends after a newline this close to the cut
)

// searchSpec is ctx_search on the v2 surface (upstream surface spec §3.1, U:tools/search.ts:23-30).
var searchSpec = toolSpec{
	Name: "ctx_search",
	Desc: "Example: `ctx_search({queries:[\"auth middleware\"]})`. Required: queries.\n" +
		"Searches content indexed by ctx_execute, ctx_batch and ctx_index, and earlier large Bash output, in this project. Pass several queries in one call. By default it searches the current worktree; set `scope` to `project` for all worktrees or `session` for this session only. Results from the current session rank first. Set `sort` to `timeline` for oldest-first order across this session, prior sessions and Claude memory files, paged with `after`; `offset` is for relevance order only. Set `source` with queries `[\"\"]` to read that source whole, in order, a full page per call; `More:` gives the next `offset`. When nothing matches, the reply states the scope and how many sources are indexed.",
	Fields: []field{
		{Name: "queries", Kind: kindStrings, Required: true},
		{Name: "scope", Kind: kindString, Enum: []string{"session", "worktree", "project"}},
		{Name: "source", Kind: kindString},
		{Name: "offset", Kind: kindInt, Ge0: true},
		{Name: "sort", Kind: kindString, Enum: []string{"relevance", "timeline"}},
		{Name: "after", Kind: kindInt, Ge0: true},
	},
}

// sessionEventsSource is the reserved source the state block's more: line
// names (PR 4 spec §3.1). cmgo answers it from the session_events table, not
// an indexed dump.
const sessionEventsSource = "session-events"

func registerSearch(s *mcp.Server, d *Deps) {
	s.AddTool(&mcp.Tool{
		Name:        "ctx_search",
		Title:       "Search Indexed Content",
		Description: searchSpec.Desc,
		InputSchema: searchSpec.inputSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: new(bool), OpenWorldHint: new(bool)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res := searchTool(d, req.Params.Arguments)
		d.Stats.Record(d, "ctx_search", callID(req), 0, res)
		return res, nil
	})
}

// searcher is one ctx_search call (U:search.ts:488-530).
type searcher struct {
	d                *Deps
	k                store.Key
	queries          []string
	scope, sort      string
	source           string // the source as given; "" = none
	offset           int
	after            int64
	pick             *store.Pick // the stored source named; nil = no source, or session-events
	arg              string      // the source a paging line repeats: the handle of a long label, else the given text
	note             string      // the collision line, or ""
	denied           []int64     // sources a Read deny rule covers
	mem              []store.TimelineRow
	hasSource, isErr bool
}

func searchTool(d *Deps, raw json.RawMessage) *mcp.CallToolResult {
	a, line := searchSpec.check(raw)
	if line != "" {
		return reply(line, true)
	}
	s := &searcher{d: d, k: d.key(), scope: "worktree", sort: "relevance"}
	s.queries, _ = a["queries"].([]string)
	if v, ok := a["scope"].(string); ok {
		s.scope = v
	}
	if v, ok := a["sort"].(string); ok {
		s.sort = v
	}
	if n, ok := a["offset"].(int64); ok {
		s.offset = int(n)
	}
	if n, ok := a["after"].(int64); ok {
		s.after = n
	}
	// 0 is the first page of either cursor, so only a non-zero value pages (U:search.ts:490-497).
	if s.sort == "timeline" && s.offset != 0 {
		return reply(`Invalid argument offset. Fix: drop offset; page a timeline with "after".`, true)
	}
	if s.sort == "relevance" && s.after != 0 {
		return reply(`Invalid argument after. Fix: drop after, or pass sort:"timeline".`, true)
	}
	if v, ok := a["source"].(string); ok && hookio.JSTrim(v) != "" { // a blank source names no source
		s.source, s.hasSource, s.arg = v, true, v
	}
	text, err := s.answer()
	if err != nil {
		return reply("Search error: "+err.Error(), true)
	}
	return reply(text, s.isErr)
}

func (s *searcher) answer() (string, error) {
	denied, err := s.d.deniedSources(s.k.Project)
	if err != nil {
		return "", err
	}
	s.denied = slices.Collect(maps.Keys(denied))
	if s.hasSource && s.source != sessionEventsSource {
		p, err := s.d.Store.ResolveSource(s.k, s.scope, s.source, true)
		if err != nil {
			return "", err
		}
		if glob, ok := denied[p.ID]; ok {
			s.isErr = true
			return "File access blocked by security policy: path matches Read deny pattern " + glob, nil
		}
		s.pick = &p
		if p.ID != 0 && isLongLabel(s.source) {
			s.arg = store.SourceHandle(p.ID)
		}
		s.note = collisionLine(s.source, p)
	}
	switch {
	case s.sort == "timeline":
		return s.timeline()
	case s.pick != nil && s.pick.ID != 0 && len(s.queries) == 0:
		return s.card()
	case s.hasSource && s.pick == nil:
		return s.sessionEvents()
	}
	return s.relevance()
}

// label is the source label searched: the resolved label, the given text
// when it resolves to none, or "" for no source.
func (s *searcher) label() string {
	if s.pick != nil {
		return s.pick.Label
	}
	return s.source
}

// handleID is the source id when the source resolved through a handle that no
// label equals, else 0: such a pick searches that one source (U:search.ts:118-120,
// spec 7a §2).
func (s *searcher) handleID() int64 {
	if s.pick != nil && s.pick.Via == "handle" && s.pick.ID != 0 {
		return s.pick.ID
	}
	return 0
}

// hit is one hit line: "<name> #<ord>: <snippet>".
type hit struct {
	label   string
	id      int64 // source id for a long label's handle; 0 = none
	ord     int64
	snippet string
	full    bool  // holds every query word
	bytes   int64 // the source's chunk bytes; -1 = no small-source cap
}

func (s *searcher) search(q string, offset, limit int) ([]hit, error) {
	o := store.SearchOpts{Project: s.k.Project, Worktree: s.k.Worktree, Session: s.k.Session, Scope: s.scope, Offset: offset, Limit: limit}
	if s.pick != nil {
		o.Source, o.SourceExact = s.pick.Label, true
	}
	o.SourceID, o.Exclude = s.handleID(), s.denied
	res, err := s.d.Store.SearchWithFallback(q, o)
	if err != nil {
		return nil, err
	}
	out := make([]hit, len(res))
	for i, r := range res {
		snip := s.d.Store.Snippet(r.Content, q, store.SnippetMaxBytes)
		out[i] = hit{r.Source, r.SourceID, int64(r.Ord), snip, r.Full, r.SourceBytes}
	}
	return out, nil
}

// relevance is U:search.ts:304-374 without memory hits and the position listing.
func (s *searcher) relevance() (string, error) {
	fetched := make([][]hit, len(s.queries))
	none := 0 // queries with no hit in the named source at offset 0
	for i, q := range s.queries {
		hits, err := s.search(q, s.offset, searchReplyHits+1)
		if err != nil {
			return "", err
		}
		fetched[i] = hits
		if s.pick != nil && len(hits) == 0 {
			first := hits
			if s.offset > 0 {
				if first, err = s.search(q, 0, 1); err != nil {
					return "", err
				}
			}
			if len(first) == 0 {
				none++
			}
		}
	}
	// No query word in the named source: its text in order (D-1372-ORDERED-READ-1).
	if none > 0 && none == len(s.queries) && s.pick.ID != 0 && s.pick.InScope {
		if text, ok, err := s.orderedRead(); err != nil || ok {
			return text, err
		}
	}
	return s.hitsReply(fetched)
}

// sessionEvents lists up to searchReplyHits matching events per query, newest
// first, paged like relevance (upstream surface plan decision 7).
// scope:"session" narrows them to this session (PR 4 spec §8); with no
// session id it gives zero hits, never the whole project.
func (s *searcher) sessionEvents() (string, error) {
	fetched := make([][]hit, len(s.queries))
	session := ""
	if s.scope == "session" {
		if s.k.Session == "" {
			return s.hitsReply(fetched)
		}
		session = s.k.Session
	}
	for i, q := range s.queries {
		evs, err := s.d.Store.SessionEventsForSearch(s.k.Project, session, q, "", s.offset+searchReplyHits+1)
		if err != nil {
			return "", err
		}
		for _, e := range evs[min(s.offset, len(evs)):] {
			fetched[i] = append(fetched[i], hit{e.Category, 0, e.ID, capBytes(e.Data, store.SnippetMaxBytes), false, -1})
		}
	}
	return s.hitsReply(fetched)
}

// replyHits is U:search.ts:240-245: a top hit that holds every query word
// shows leanHits hits, plus any further full hit up to the page; otherwise the page.
func replyHits(hits []hit) int {
	size := min(searchReplyHits, len(hits))
	if size == 0 || !hits[0].full {
		return size
	}
	n := min(leanHits, size)
	for n < size && hits[n].full {
		n++
	}
	return n
}

// hitsReply builds the hit lines of every query. Hits are kept whole: when
// the next line would pass outputCap, that query and every later one get a
// More: line from the first hit not shown. A hit shown for an earlier query
// is named in a Same as above: line, and a source's hit lines stay within
// smallSourceShare of its bytes, spread over the queries (U:search.ts:304-374).
func (s *searcher) hitsReply(fetched [][]hit) (string, error) {
	empty := true
	for _, h := range fetched {
		empty = empty && len(h) == 0
	}
	if empty {
		return s.zeroHits(s.offset)
	}
	moreText := func(qs []string, pos int) string {
		return "More: " + callText(qs, s.scope, s.arg, s.hasSource, "offset:"+strconv.Itoa(pos))
	}
	reserve := 0 // one paging line per query at its largest cursor
	for _, q := range s.queries {
		reserve += len(moreText([]string{q}, s.offset+searchReplyHits)) + 1
	}
	var lines []string
	used := 0
	if s.note != "" {
		lines, used = append(lines, s.note), len(s.note)+1
	}
	type cursor struct {
		q   string
		pos int
	}
	var mores []cursor
	spent := map[int64]int{}     // hit bytes shown so far, per source
	shown := map[[2]int64]bool{} // (source id, ord) of every hit line already in the reply
	stopped := false
	for qi, q := range s.queries {
		if stopped {
			mores = append(mores, cursor{q, s.offset})
			continue
		}
		head := "Query " + string(hookio.QuoteString(q)) + ":"
		lines, used = append(lines, head), used+len(head)+1
		take := replyHits(fetched[qi])
		page := fetched[qi][:take]
		var again []string // labels with a chunk shown above, in first-seen order
		ords := map[string][]string{}
		mine := map[int64]bool{} // sources with a new hit line in this query
		cut := -1
		for i, h := range page {
			key := [2]int64{h.id, h.ord}
			name := shownLabel(h.label, h.id)
			// A session event hit (id 0) is never deduped: that search is unchanged (ranking spec §8).
			if shown[key] && h.id != 0 {
				if ords[name] == nil {
					again = append(again, name)
				}
				ords[name] = append(ords[name], strconv.FormatInt(h.ord, 10))
				continue
			}
			line := name + " #" + strconv.FormatInt(h.ord, 10) + ": " + h.snippet
			if used+len(line)+1+reserve > outputCap {
				cut, stopped = s.offset+i, true
				break
			}
			if h.bytes >= 0 && mine[h.id] && float64(spent[h.id]+len(line)+1) > float64(h.bytes)*smallSourceShare*float64(qi+1)/float64(len(s.queries)) {
				cut = s.offset + i
				break
			}
			lines, used = append(lines, line), used+len(line)+1
			shown[key], mine[h.id] = true, true // mine[0] is harmless: an event hit has bytes -1
			spent[h.id] += len(line) + 1
		}
		if len(again) > 0 {
			parts := make([]string, len(again))
			for i, n := range again {
				parts[i] = n + " (chunk " + strings.Join(ords[n], ",") + ")"
			}
			line := "Same as above: " + strings.Join(parts, "; ")
			// Informational: left out whole when it would pass the cap (ranking:same-above-budget).
			if used+len(line)+1+reserve <= outputCap {
				lines, used = append(lines, line), used+len(line)+1
			}
		}
		if cut >= 0 {
			mores = append(mores, cursor{q, cut})
		} else if len(fetched[qi]) > take {
			mores = append(mores, cursor{q, s.offset + take})
		}
	}
	// Queries that stop at one cursor share one More: line, in first-appearance order.
	var order []int
	byPos := map[int][]string{}
	for _, m := range mores {
		if _, ok := byPos[m.pos]; !ok {
			order = append(order, m.pos)
		}
		byPos[m.pos] = append(byPos[m.pos], m.q)
	}
	for _, pos := range order {
		lines = append(lines, moreText(byPos[pos], pos))
	}
	return strings.Join(lines, "\n"), nil
}

// zeroHits is U:search.ts:65-82: the scope and the source count, and for an
// explicit source with no row in the scope, where it is stored or which
// sources are. n counts mem only in timeline mode (decision 11).
func (s *searcher) zeroHits(offset int) (string, error) {
	inScope, err := s.d.Store.CountSources(s.k, s.scope, s.label(), s.denied...)
	if err != nil {
		return "", err
	}
	n := strconv.Itoa(inScope + len(s.mem))
	head := `No hits in scope "` + s.scope + `" across ` + n + " source(s)."
	if s.pick == nil || inScope > 0 {
		if offset > 0 {
			return "No more hits past offset " + strconv.Itoa(offset) + ` in scope "` + s.scope + `" across ` + n + " source(s).", nil
		}
		return head, nil
	}
	if s.pick.ID != 0 {
		wider := "project"
		if s.scope == "session" {
			c, err := s.d.Store.CountSources(s.k, "worktree", s.label(), s.denied...)
			if err != nil {
				return "", err
			}
			if c > 0 {
				wider = "worktree"
			}
		}
		return head + "\nSource " + string(hookio.QuoteString(s.arg)) + ` is stored in scope "` + wider + `": ` +
			callText(s.queries, wider, s.arg, true, "") + " searches it.", nil
	}
	s.isErr = true
	line := "Source " + string(hookio.QuoteString(s.arg)) + ` is not a stored source in scope "` + s.scope + `".`
	rows, err := s.d.Store.StoredSources(s.k, s.scope, 6, s.denied...)
	if err != nil {
		return head + "\n" + line, err
	}
	if len(rows) == 0 { // nothing stored: how to store one (U:search.ts:100)
		return head + "\n" + line + "\nctx_index stores one: ctx_index({content:\"...\", source:" + string(hookio.QuoteString(s.arg)) + "}).", nil
	}
	var names []string
	for _, r := range rows[:min(5, len(rows))] {
		if isLongLabel(r.Label) {
			names = append(names, store.SourceHandle(r.ID))
		} else {
			names = append(names, string(hookio.QuoteString(r.Label)))
		}
	}
	more := ""
	if len(rows) > 5 {
		more = ", ..."
	}
	return head + "\n" + line + "\nStored sources, newest first: " + strings.Join(names, ", ") + more + ". " +
		callText(nil, s.scope, "", false, `sort:"timeline"`) + " lists them all.", nil
}

// card is the source card for empty queries (U:search.ts:120-133): handle,
// label size, chunks, bytes, then the label a page of labelPageBytes at a time.
func (s *searcher) card() (string, error) {
	c, err := s.d.Store.SourceCard(s.pick.ID)
	if err != nil {
		return "", err
	}
	text, next, total := labelPage(c.Label, s.offset, labelPageBytes)
	lines := []string{
		"Source " + store.SourceHandle(s.pick.ID) + ": label " + groupDigits(int64(total)) + " B, " + strconv.Itoa(c.Chunks) +
			" chunk(s), " + groupDigits(c.Bytes) + " B of " + c.Kind + ".",
		"Label:",
		text,
	}
	if next >= 0 {
		lines = append(lines, "More: "+callText(nil, s.scope, s.arg, true, "offset:"+strconv.Itoa(next)))
	}
	return strings.Join(lines, "\n"), nil
}

// orderedRead is the source text in order from offset, one page within
// outputCap (U:search.ts:401-430). ok is false for an empty text.
func (s *searcher) orderedRead() (text string, ok bool, err error) {
	p := s.pick
	txt, err := s.d.Store.SourceText(p.ID)
	if err != nil || txt == "" {
		return "", false, err
	}
	total := len(txt)
	name := string(hookio.QuoteString(p.Label))
	if isLongLabel(p.Label) {
		name = shownLabel(p.Label, p.ID)
	}
	start := min(s.offset, total)
	for start < total && !utf8.RuneStart(txt[start]) {
		start++
	}
	if start >= total {
		return "No more text past offset " + strconv.Itoa(start) + " in source " + name + " (" + strconv.Itoa(total) + " B).", true, nil
	}
	note := ""
	if s.note != "" {
		note = " " + s.note
	}
	headOf := func(end int) string {
		return "Source " + name + " in order, bytes " + strconv.Itoa(start) + "-" + strconv.Itoa(end) + " of " + strconv.Itoa(total) + ":" + note
	}
	moreOf := func(end int) string {
		return "More: " + callText([]string{""}, s.scope, s.arg, true, "offset:"+strconv.Itoa(end))
	}
	end := total
	if len(headOf(total))+1+(total-start) > outputCap {
		end = start + outputCap - len(headOf(total)) - 1 - len(moreOf(total)) - 1
		for end > start && !utf8.RuneStart(txt[end]) {
			end--
		}
		if nl := strings.LastIndexByte(txt[start:end], '\n'); nl >= 0 && start+nl+1 > end-orderedLineBack {
			end = start + nl + 1
		}
	}
	out := headOf(end) + "\n" + txt[start:end]
	if end < total {
		out += "\n" + moreOf(end)
	}
	return out, true, nil
}

// timeline lists rows oldest first, a whole timestamp group at a time, so the
// after cursor never skips a row (U:search.ts:445-480). queries are ignored
// (decision 2); they come back only in the more: line.
func (s *searcher) timeline() (string, error) {
	if s.scope != "session" && !s.hasSource {
		for _, f := range memory.AutoMemoryFiles(s.d.Cfg.ProjectDir, s.d.Cfg.ClaudeDir) {
			// Whole ms, as the after cursor is: two files in one ms then share a group.
			ts := time.UnixMilli(f.Mod.UnixMilli()).UTC()
			s.mem = append(s.mem, store.TimelineRow{TS: ts, Label: "memory " + f.Label, Text: f.Text, Kind: 2})
		}
	}
	rows, more, err := s.d.Store.Timeline(s.k, s.scope, s.label(), s.handleID(), s.after, searchPageSize, s.mem, s.denied...)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return s.zeroHits(0)
	}
	moreText := func(ms int64) string {
		return "more: " + callText(s.queries, s.scope, s.arg, s.hasSource, `sort:"timeline", after:`+strconv.FormatInt(ms, 10))
	}
	reserve := len(moreText(rows[len(rows)-1].TS.UnixMilli())) + 1
	var lines []string
	used := 0
	if s.note != "" {
		lines, used = append(lines, s.note), len(s.note)+1
	}
	last := int64(-1)
	for i := 0; i < len(rows); {
		ts := rows[i].TS
		var group []string
		size := 0
		for ; i < len(rows) && rows[i].TS.Equal(ts); i++ {
			line := timelineLine(rows[i])
			group, size = append(group, line), size+len(line)+1
		}
		if last >= 0 && used+size+reserve > outputCap {
			more = true
			break
		}
		lines, used, last = append(lines, group...), used+size, ts.UnixMilli()
	}
	if more && last >= 0 {
		lines = append(lines, moreText(last))
	}
	return strings.Join(lines, "\n"), nil
}

// timelineLine: "[<ISO ts>] <name>[ #<seq>] <first line>" (U:search.ts:433-438).
func timelineLine(r store.TimelineRow) string {
	first, _, _ := strings.Cut(r.Text, "\n")
	seq := ""
	if r.Seq != 0 {
		seq = " #" + strconv.FormatInt(r.Seq, 10)
	}
	return "[" + r.TS.UTC().Format("2006-01-02T15:04:05.000Z") + "] " + shownLabel(r.Label, r.SourceID) + seq + " " + first
}

// callText is the call a paging line repeats: the same queries, scope and
// source, plus the cursor ("" = the call as is) (U:search.ts:136-139).
func callText(queries []string, scope, source string, hasSource bool, cursor string) string {
	qs := make([]string, len(queries))
	for i, q := range queries {
		qs[i] = string(hookio.QuoteString(q))
	}
	out := "ctx_search({queries:[" + strings.Join(qs, ",") + "], scope:" + string(hookio.QuoteString(scope))
	if hasSource {
		out += ", source:" + string(hookio.QuoteString(source))
	}
	if cursor != "" {
		out += ", " + cursor
	}
	return out + "})"
}

// isLongLabel: a label over echoMaxBytes is shown by its handle (U:fts.ts:791-793).
func isLongLabel(label string) bool { return len(label) > echoMaxBytes }

// shownLabel is how a reply names a source: its label, or for a long label
// its handle (id 0 = none) and a preview (U:fts.ts:799-802).
func shownLabel(label string, id int64) string {
	if !isLongLabel(label) {
		return label
	}
	h := ""
	if id != 0 {
		h = store.SourceHandle(id) + " "
	}
	return h + "[label (" + groupDigits(int64(len(label))) + " B): " + capBytes(label, labelPreviewBytes) + "…]"
}

// indexedLabelLine is the second part of a ctx_index reply: the label, or a
// long label's size and head (U:fts.ts:805-809).
func indexedLabelLine(label string, id int64) string {
	if !isLongLabel(label) {
		return "Label: " + label
	}
	return "Its label (" + groupDigits(int64(len(label))) + " B): " + capBytes(label, labelPreviewBytes) +
		"…; ctx_search({queries:[], source:" + string(hookio.QuoteString(store.SourceHandle(id))) + "}) reads it whole."
}

// groupDigits: 17006 -> "17,006" (U:fts.ts:766-774).
func groupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// labelPage is the byte page [start, end) of a label, both ends on a whole
// code point; next is -1 when the label ends there (U:fts.ts:751-758).
func labelPage(label string, offset, max int) (text string, next, total int) {
	total = len(label)
	start := min(offset, total)
	for start < total && !utf8.RuneStart(label[start]) {
		start++
	}
	end := min(start+max, total)
	for end < total && end > start && !utf8.RuneStart(label[end]) {
		end--
	}
	next = -1
	if end < total {
		next = end
	}
	return label[start:end], next, total
}

// collisionLine is the line a reply adds when the given text was a label
// here and another source's handle (U:fts.ts:744-748).
func collisionLine(given string, p store.Pick) string {
	if p.Other == nil || p.ID == 0 {
		return ""
	}
	tail := ", search it with source:" + string(hookio.QuoteString(p.Other.Label)) + "."
	if isLongLabel(p.Other.Label) {
		tail = ", search it by its full label."
	}
	return "Source " + string(hookio.QuoteString(given)) + ": used the label " + shownLabel(p.Label, 0) + " (" + store.SourceHandle(p.ID) +
		"); handle " + store.SourceHandle(p.Other.ID) + " is " + shownLabel(p.Other.Label, 0) + tail
}
