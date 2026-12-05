// Package state renders the session state block that SessionStart injects
// after a compaction and ctx_resume returns on demand (PR 4 spec §3). It is a
// port of v2.2.7's U:compaction/candidates.ts, score.ts and render.ts, with
// cmgo's line forms. It is hook-linkable: it imports only the standard
// library and internal/hookio.
package state

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/lang315/context-mode-go/internal/hookio"
)

// Event is one session_events row: its id (v2's seq), type and data.
type Event struct {
	ID         int64
	Type, Data string
}

// Source is one sources row of the session.
type Source struct {
	ID    int64
	Label string
}

// Input is what the block is rendered from. Events and Sources are in id order.
type Input struct {
	Session string
	Upto    int64 // max event id of the session, 0 with none
	Events  []Event
	Sources []Source
}

// Empty reports a session with no event and no source (spec §4, Q75).
func (in Input) Empty() bool { return in.Upto == 0 && len(in.Sources) == 0 }

const (
	Budget     = 2048 // STATE_BUDGET, UTF-8 bytes
	PointerMin = 640  // POINTER_MIN: a longer line becomes a ctx_resume pointer

	// CmgoMoreTail ends cmgo's more: call: session events are a reserved source (spec §3.1).
	CmgoMoreTail = `, source:"session-events", scope:"session"`

	closeTag      = "</context_mode_state>"
	maxCandidates = 85  // MAX_CANDIDATES, per section
	maxTotal      = 340 // MAX_CANDIDATES_TOTAL
	sectionDecay  = 0.7 // RATIO_SECTION_DECAY
)

// Sections in block order; the pinned now line is separate.
const (
	secError = iota
	secEdit
	secDecision
	secAsked
	secSource
	numSections
)

var weight = [numSections]int{secError: 900, secEdit: 400, secDecision: 700, secAsked: 500, secSource: 200}

type cand struct {
	section int
	id      int64
	text    string // the full line text, lead included
	count   int    // repeat count of the line's key
	query   string // the more: query when skipped; "" for none
}

type candSet struct {
	now  *cand
	rest []cand // errors, edits, decisions, asked, sources; each in id order
}

// firstLine is the first line of s that has text, \r as a space (U:candidates.ts:30-36).
func firstLine(s string) string {
	t := strings.TrimLeftFunc(s, hookio.IsJSSpace)
	if t == "" {
		return ""
	}
	i := len(s) - len(t)
	start := strings.LastIndexByte(s[:i], '\n') + 1
	end := len(s)
	if nl := strings.IndexByte(s[i:], '\n'); nl >= 0 {
		end = i + nl
	}
	return strings.ReplaceAll(s[start:end], "\r", " ")
}

// decisionKey is the question of "Q: <question> → A: <answer>", else the
// whole data (legacy "answer: …" rows; plan decision 2).
func decisionKey(data string) string {
	if rest, ok := strings.CutPrefix(data, "Q: "); ok {
		if q, _, ok := strings.Cut(rest, " → A: "); ok {
			return q
		}
	}
	return data
}

// keyed keeps the newest event per key and counts the events of each key,
// in the order keys first appear; the result is sorted by the kept event id.
type keyed struct {
	order []string
	last  map[string]Event
	count map[string]int
}

func (k *keyed) add(key string, e Event) {
	if k.last == nil {
		k.last, k.count = map[string]Event{}, map[string]int{}
	}
	if _, ok := k.last[key]; !ok {
		k.order = append(k.order, key)
	}
	k.last[key] = e
	k.count[key]++
}

func (k *keyed) cands(section int, text func(key string, e Event, n int) string, query bool) []cand {
	out := make([]cand, 0, len(k.order))
	for _, key := range k.order {
		e, n := k.last[key], k.count[key]
		c := cand{section: section, id: e.ID, text: text(key, e, n), count: n}
		if query {
			c.query = key
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b cand) int { return cmpID(a.id, b.id) })
	return out
}

func cmpID(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func capSection(l []cand) []cand {
	if len(l) > maxCandidates {
		return l[len(l)-maxCandidates:]
	}
	return l
}

func candidates(in Input) candSet {
	var prompts []Event
	var errs, edits, decs keyed
	for _, e := range in.Events {
		if e.Data == "" {
			continue
		}
		switch e.Type {
		case "user_prompt":
			prompts = append(prompts, e)
		case "error_tool":
			errs.add(firstLine(e.Data), e)
		case "file_edit", "file_write":
			edits.add(e.Data, e)
		case "decision_question":
			decs.add(decisionKey(e.Data), e)
		}
	}
	var set candSet
	var asked []cand
	if n := len(prompts); n > 0 {
		last := prompts[n-1]
		set.now = &cand{id: last.ID, text: "now: " + firstLine(last.Data), count: 1}
		for _, p := range prompts[:n-1] {
			asked = append(asked, cand{section: secAsked, id: p.ID, text: "asked #" + itoa(p.ID) + ": " + firstLine(p.Data), count: 1})
		}
	}
	var sources []cand
	for _, s := range in.Sources {
		sources = append(sources, cand{section: secSource, id: s.ID, text: "source s" + strconv.FormatInt(s.ID, 36) + ": " + s.Label, count: 1})
	}
	sections := [][]cand{
		errs.cands(secError, func(k string, e Event, _ int) string { return "error #" + itoa(e.ID) + ": " + k }, true),
		edits.cands(secEdit, func(k string, _ Event, n int) string { return "edited " + k + " x" + strconv.Itoa(n) }, true),
		decs.cands(secDecision, func(_ string, e Event, _ int) string { return "decided #" + itoa(e.ID) + ": " + firstLine(e.Data) }, true),
		asked,
		sources,
	}
	for _, l := range sections {
		set.rest = append(set.rest, capSection(l)...)
	}
	total := len(set.rest)
	if set.now != nil {
		total++
	}
	if total <= maxTotal {
		return set
	}
	// Drop exactly total-maxTotal of the non-pinned candidates, lowest id
	// first, by position: event and source ids are separate sequences, so an
	// id can name two candidates (ties go by section order).
	order := make([]int, len(set.rest))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmpID(set.rest[a].id, set.rest[b].id) })
	drop := make([]bool, len(set.rest))
	for _, i := range order[:total-maxTotal] {
		drop[i] = true
	}
	kept := set.rest[:0]
	for i, c := range set.rest {
		if !drop[i] {
			kept = append(kept, c)
		}
	}
	set.rest = kept
	return set
}

// score is weight × (1 + floor(log2(count))); no age decay on Claude Code (Q59).
func score(c cand) int {
	bonus := 1
	for n := max(1, c.count); n > 1; n >>= 1 {
		bonus++
	}
	return weight[c.section] * bonus
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// lineOf is the rendered line: a pointer when the text is over PointerMin,
// except for a source, whose id ctx_resume cannot read (spec §3.2 erratum).
func lineOf(c cand, prefix string) string {
	if n := len(c.text); n > PointerMin && c.section != secSource {
		id := itoa(c.id)
		return "#" + id + " (" + strconv.Itoa(n) + " B) " + prefix + "ctx_resume(seq:" + id + ")"
	}
	return c.text
}

func moreLine(queries []string, prefix, tail string) string {
	q := make([]string, len(queries))
	for i, s := range queries {
		q[i] = string(hookio.QuoteString(s))
	}
	return "more: " + prefix + "ctx_search(queries:[" + strings.Join(q, ",") + "]" + tail + ")"
}

// pickQueries is step 7: the skipped lines' queries in id order, without
// repeats, added while they fit in room bytes; it stops at the first that does not.
func pickQueries(skipped []cand, room int, prefix, tail string) []string {
	skipped = slices.Clone(skipped)
	slices.SortStableFunc(skipped, func(a, b cand) int { return cmpID(a.id, b.id) })
	empty := len(moreLine(nil, prefix, tail))
	var qs []string
	seen := map[string]bool{}
	for _, c := range skipped {
		if c.query == "" || seen[c.query] {
			continue
		}
		if len(moreLine(append(qs, c.query), prefix, tail))-empty > room {
			break
		}
		qs = append(qs, c.query)
		seen[c.query] = true
	}
	return qs
}

// Render returns the block (U:render.ts renderState). prefix is put before
// tool names (mcp__cmgo__ in the hook, "" in ctx_resume); moreTail ends the
// more: call (CmgoMoreTail, or v2's form in the golden test).
func Render(in Input, prefix, moreTail string) string {
	set := candidates(in)
	openTag := `<context_mode_state session="` + in.Session + `" upto="` + itoa(in.Upto) + `">`
	budget := Budget - (len(openTag) + 1 + len(moreLine(nil, prefix, moreTail)) + 1 + len(closeTag))
	used := 0
	pinned := ""
	if set.now != nil {
		pinned = lineOf(*set.now, prefix)
		used += len(pinned) + 1
	}

	// Budgeted lazy greedy: best score × 0.7^k / bytes, ties to the higher id.
	// A line that does not fit is skipped; smaller ones may still fit.
	remaining := slices.Clone(set.rest)
	var k [numSections]int
	var taken, skipped []cand
	for len(remaining) > 0 {
		best, bestRatio := 0, math.Inf(-1)
		for i, c := range remaining {
			r := float64(score(c)) * math.Pow(sectionDecay, float64(k[c.section])) / float64(len(c.text))
			if r > bestRatio || (r == bestRatio && c.id > remaining[best].id) {
				best, bestRatio = i, r
			}
		}
		c := remaining[best]
		remaining = slices.Delete(remaining, best, best+1)
		if n := len(lineOf(c, prefix)) + 1; used+n <= budget {
			used += n
			taken = append(taken, c)
			k[c.section]++
		} else {
			skipped = append(skipped, c)
		}
	}

	slices.SortStableFunc(taken, func(a, b cand) int {
		if a.section != b.section {
			return a.section - b.section
		}
		return cmpID(a.id, b.id)
	})
	lines := []string{openTag}
	if set.now != nil {
		lines = append(lines, pinned)
	}
	for _, c := range taken {
		lines = append(lines, lineOf(c, prefix))
	}
	lines = append(lines, moreLine(pickQueries(skipped, budget-used, prefix, moreTail), prefix, moreTail), closeTag)
	return strings.Join(lines, "\n")
}
