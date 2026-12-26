package mcpserver

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lang315/context-mode-go/internal/config"
	"github.com/lang315/context-mode-go/internal/security"
	"github.com/lang315/context-mode-go/internal/store"
)

// index stores chunks under label in the harness project.
func (h *harness) index(label string, chunks ...store.Chunk) int64 {
	h.t.Helper()
	r, err := h.Deps.Store.Index(h.Deps.key(), label, chunks)
	if err != nil {
		h.t.Fatal(err)
	}
	return r.SourceID
}

// events inserts session events for project (the harness project when "").
func (h *harness) events(sessionID, project string, evs ...store.Event) {
	h.t.Helper()
	if project == "" {
		project = h.Deps.Cfg.ProjectKey
	}
	if _, err := h.Deps.Store.InsertEvents(sessionID, project, "PostToolUse", evs); err != nil {
		h.t.Fatal(err)
	}
}

// exec runs one statement on the harness DB from a second connection.
func (h *harness) exec(query string, args ...any) {
	h.t.Helper()
	db, err := sql.Open("sqlite3", (&url.URL{Scheme: "file", Path: h.Deps.Cfg.DBPath}).String()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		h.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		h.t.Fatal(err)
	}
}

// searchHarness is a harness whose current session is s1.
func searchHarness(t *testing.T) *harness {
	h := newHarness(t, nil)
	h.Deps.Session = func() string { return "s1" }
	return h
}

// chunks returns n chunks with distinct titles whose content is body + " <i>".
func chunks(n int, body string) []store.Chunk {
	out := make([]store.Chunk, n)
	for i := range out {
		out[i] = store.Chunk{Title: fmt.Sprintf("c%d", i), Content: fmt.Sprintf("%s %d", body, i)}
	}
	return out
}

func wantReply(t *testing.T, h *harness, args, want string, wantErr bool) {
	t.Helper()
	if out, isErr := h.call("ctx_search", args); out != want || isErr != wantErr {
		t.Errorf("%s: isError=%v\n%s\nwant isError=%v\n%s", args, isErr, out, wantErr, want)
	}
}

func TestSearchArgErrors(t *testing.T) {
	h := searchHarness(t)
	h.index("docs", store.Chunk{Title: "A", Content: "alpha beta"})
	wantReply(t, h, `{"queries":["a"],"sort":"timeline","offset":3}`, `Invalid argument offset. Fix: drop offset; page a timeline with "after".`, true)
	wantReply(t, h, `{"queries":["a"],"after":5}`, `Invalid argument after. Fix: drop after, or pass sort:"timeline".`, true)
	for _, args := range []string{`{"queries":["alpha"],"offset":0}`, `{"queries":["alpha"],"sort":"timeline","offset":0}`, `{"queries":["alpha"],"after":0}`} {
		if out, isErr := h.call("ctx_search", args); isErr || strings.HasPrefix(out, "Invalid argument") {
			t.Errorf("%s: isError=%v %q", args, isErr, out)
		}
	}
}

func TestSearchZeroHits(t *testing.T) {
	h := searchHarness(t)
	h.index("docs", store.Chunk{Title: "A", Content: "alpha beta"})
	wantReply(t, h, `{"queries":["qqqzzz"]}`, `No hits in scope "worktree" across 1 source(s).`, false)
	wantReply(t, h, `{"queries":["qqqzzz"],"offset":5}`, `No more hits past offset 5 in scope "worktree" across 1 source(s).`, false)
	wantReply(t, h, `{"queries":["qqqzzz"],"source":"  "}`, `No hits in scope "worktree" across 1 source(s).`, false)
	wantReply(t, h, `{"queries":[]}`, `No hits in scope "worktree" across 1 source(s).`, false)
}

func TestSearchUnknownSource(t *testing.T) {
	h := searchHarness(t)
	wantReply(t, h, `{"queries":["alpha"],"source":"nope"}`,
		"No hits in scope \"worktree\" across 0 source(s).\nSource \"nope\" is not a stored source in scope \"worktree\".\nctx_index stores one: ctx_index({content:\"...\", source:\"nope\"}).", true)
	for _, l := range []string{"docs", "a", "b", "c", "d", "e"} {
		h.index(l, store.Chunk{Title: "A", Content: "alpha"})
	}
	wantReply(t, h, `{"queries":["alpha"],"source":"nope"}`, "No hits in scope \"worktree\" across 0 source(s).\n"+
		"Source \"nope\" is not a stored source in scope \"worktree\".\n"+
		`Stored sources, newest first: "e", "d", "c", "b", "a", .... ctx_search({queries:[], scope:"worktree", sort:"timeline"}) lists them all.`, true)
}

func TestSearchWiderScope(t *testing.T) {
	h := searchHarness(t)
	k := h.Deps.key()
	k.Session = "s2"
	if _, err := h.Deps.Store.Index(k, "docs", []store.Chunk{{Title: "A", Content: "alpha beta"}}); err != nil {
		t.Fatal(err)
	}
	wantReply(t, h, `{"queries":["alpha"],"scope":"session","source":"docs"}`, "No hits in scope \"session\" across 0 source(s).\n"+
		`Source "docs" is stored in scope "worktree": ctx_search({queries:["alpha"], scope:"worktree", source:"docs"}) searches it.`, false)
}

var hitLine = regexp.MustCompile(`^docs #\d: alpha`)

func TestSearchHits(t *testing.T) {
	h := searchHarness(t)
	h.index("docs", padded(chunks(7, "alpha")...)...)
	out, isErr := h.call("ctx_search", `{"queries":["alpha"]}`)
	lines := strings.Split(out, "\n")
	if isErr || len(lines) != 7 || lines[0] != `Query "alpha":` || lines[6] != `More: ctx_search({queries:["alpha"], scope:"worktree", offset:5})` {
		t.Fatalf("isError=%v\n%s", isErr, out)
	}
	for _, l := range lines[1:6] {
		if !hitLine.MatchString(l) {
			t.Errorf("hit line %q", l)
		}
	}
	out, _ = h.call("ctx_search", `{"queries":["alpha"],"offset":5}`)
	if lines := strings.Split(out, "\n"); len(lines) != 3 || !hitLine.MatchString(lines[1]) || !hitLine.MatchString(lines[2]) {
		t.Fatalf("offset 5:\n%s", out)
	}
}

func TestSearchMoreGrouped(t *testing.T) {
	h := searchHarness(t)
	h.index("docs", padded(chunks(7, "alpha beta")...)...)
	out, _ := h.call("ctx_search", `{"queries":["alpha","beta"]}`)
	if !strings.HasSuffix(out, "\nMore: ctx_search({queries:[\"alpha\",\"beta\"], scope:\"worktree\", offset:5})") || strings.Count(out, "More:") != 1 {
		t.Fatalf("%s", out)
	}
}

var searchMoreLine = regexp.MustCompile(`^More: ctx_search\(\{queries:(\[.*\]), scope:"worktree", offset:(\d+)\}\)$`)

func TestSearchCapCut(t *testing.T) {
	h := searchHarness(t)
	words := []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot"}
	for _, w := range words { // one source per word, so no hit is "Same as above"
		h.index("docs-"+w, padded(chunks(7, w+" "+strings.Repeat("x", 750))...)...)
	}
	out, _ := h.call("ctx_search", `{"queries":["alpha","bravo","charlie","delta","echo","foxtrot"]}`)
	if len(out) > outputCap {
		t.Fatalf("reply %d B", len(out))
	}
	shown := map[string]int{} // query -> hit lines
	paged := map[string]int{} // query -> More offset
	q := ""
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "Query "):
			q, _ = strconv.Unquote(strings.TrimSuffix(strings.TrimPrefix(l, "Query "), ":"))
		case strings.HasPrefix(l, "docs-"):
			shown[q]++
		case strings.HasPrefix(l, "More: "):
			m := searchMoreLine.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("More line %q", l)
			}
			pos, _ := strconv.Atoi(m[2])
			for _, w := range regexp.MustCompile(`"(\w+)"`).FindAllStringSubmatch(m[1], -1) {
				paged[w[1]] = pos
			}
		}
	}
	if !strings.HasPrefix(out[strings.LastIndex(out, "\n")+1:], "More: ") || shown["foxtrot"] != 0 {
		t.Fatalf("no cut:\n%s", out)
	}
	for _, w := range words {
		if p, ok := paged[w]; !ok || p != shown[w] {
			t.Errorf("%s: %d shown, More offset %d (%v)", w, shown[w], p, ok)
		}
	}
}

func TestSearchCard(t *testing.T) {
	h := searchHarness(t)
	h.index("docs", store.Chunk{Title: "A", Content: "alpha beta\n"})
	wantReply(t, h, `{"queries":[],"source":"docs"}`, "Source s1: label 4 B, 1 chunk(s), 11 B of content.\nLabel:\ndocs", false)
}

var orderedMore = regexp.MustCompile(`\nMore: ctx_search\(\{queries:\[""\], scope:"worktree", source:"([^"]+)", offset:(\d+)\}\)$`)

// readOrdered follows the ordered-read pages of source and returns their texts joined.
func readOrdered(t *testing.T, h *harness, source string, total int) string {
	t.Helper()
	head := regexp.MustCompile(`^Source "` + regexp.QuoteMeta(source) + `" in order, bytes (\d+)-(\d+) of ` + strconv.Itoa(total) + `:$`)
	var all strings.Builder
	offset := 0
	for range 20 {
		out, isErr := h.call("ctx_search", fmt.Sprintf(`{"queries":[""],"source":%q,"offset":%d}`, source, offset))
		if isErr || len(out) > outputCap {
			t.Fatalf("offset %d: isError=%v, %d B", offset, isErr, len(out))
		}
		first, rest, _ := strings.Cut(out, "\n")
		m := head.FindStringSubmatch(first)
		if m == nil || m[1] != strconv.Itoa(offset) {
			t.Fatalf("offset %d head %q", offset, first)
		}
		more := orderedMore.FindStringSubmatchIndex(rest)
		if more == nil {
			return all.String() + rest
		}
		all.WriteString(rest[:more[0]])
		offset, _ = strconv.Atoi(rest[more[4]:more[5]])
		if m[2] != strconv.Itoa(offset) {
			t.Fatalf("head end %s, More offset %d", m[2], offset)
		}
	}
	t.Fatal("more than 20 pages")
	return ""
}

func TestOrderedReadPagesJoin(t *testing.T) {
	h := searchHarness(t)
	var b strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&b, "%05d é alpha brav\n", i) // 20 B
	}
	text := b.String()
	if len(text) != 40000 {
		t.Fatalf("fixture %d B", len(text))
	}
	h.index("big", store.ChunkSpans(text, store.ChunkMaxBytes)...)
	if got := readOrdered(t, h, "big", 40000); got != text {
		t.Fatalf("pages join to %d B, want %d", len(got), len(text))
	}
	wantReply(t, h, `{"queries":[""],"source":"big","offset":999999}`, `No more text past offset 40000 in source "big" (40000 B).`, false)
}

func TestOrderedReadBash(t *testing.T) {
	h := searchHarness(t)
	var b strings.Builder
	for i := 0; b.Len() < 30000; i++ {
		fmt.Fprintf(&b, "row %d   \n\n\n", i) // trailing spaces and blank runs the chunker drops
	}
	raw := b.String()
	if _, err := h.Deps.Store.IndexBashOutput(h.Deps.key(), "bash:t1", raw, store.ChunkPlainText(raw, 20), 1, 1, ""); err != nil {
		t.Fatal(err)
	}
	if got := readOrdered(t, h, "bash:t1", len(raw)); got != raw {
		t.Fatalf("pages join to %d B, want %d", len(got), len(raw))
	}
}

func TestOrderedReadOffsetPastHits(t *testing.T) {
	h := searchHarness(t)
	h.index("docs", chunks(2, "alpha")...)
	wantReply(t, h, `{"queries":["alpha"],"source":"docs","offset":5}`, `No more hits past offset 5 in scope "worktree" across 1 source(s).`, false)
}

func TestOrderedReadNeedsNoMatch(t *testing.T) {
	h := searchHarness(t)
	h.index("docs", chunks(2, "alpha")...)
	if out, _ := h.call("ctx_search", `{"queries":["alpha"],"source":"docs"}`); !strings.HasPrefix(out, "Query \"alpha\":\ndocs #") {
		t.Fatalf("%s", out)
	}
}

func TestSearchCollisionNote(t *testing.T) {
	h := searchHarness(t)
	h.index("s2", store.Chunk{Title: "A", Content: "one\n"})
	h.index("docs", store.Chunk{Title: "A", Content: "two\n"})
	want := `Source "s2" in order, bytes 0-4 of 4: Source "s2": used the label s2 (s1); handle s2 is docs, search it with source:"docs".` + "\none\n"
	wantReply(t, h, `{"queries":[""],"source":"s2"}`, want, false)
}

func TestSearchLongLabel(t *testing.T) {
	h := searchHarness(t)
	long := "label-" + strings.Repeat("x", 294)
	h.index(long, padded(chunks(7, "alpha")...)...)
	out, _ := h.call("ctx_search", fmt.Sprintf(`{"queries":["alpha"],"source":%q}`, long))
	lines := strings.Split(out, "\n")
	prefix := "s1 [label (300 B): " + long[:32] + "…] #"
	if len(lines) != 7 || !strings.HasPrefix(lines[1], prefix) || lines[6] != `More: ctx_search({queries:["alpha"], scope:"worktree", source:"s1", offset:5})` {
		t.Fatalf("%s", out)
	}
}

func TestSearchTimeline(t *testing.T) {
	h := searchHarness(t)
	h.events("s1", "", store.Event{Type: "t", Category: "x", Priority: 2, Data: "one"}, store.Event{Type: "t", Category: "x", Priority: 2, Data: "two"})
	h.events("s1", "", store.Event{Type: "t", Category: "decision", Priority: 2, Data: "keep\nmore"})
	h.exec("DELETE FROM session_events WHERE id < 3")
	h.exec("UPDATE session_events SET created_at = '2026-12-04 10:00:00' WHERE id = 3")
	id := h.index("docs", store.Chunk{Title: "A", Content: "alpha beta"})
	h.exec("UPDATE sources SET indexed_at = '2026-12-04 10:00:01' WHERE id = ?", id)
	wantReply(t, h, `{"queries":["a"],"sort":"timeline"}`, "[2026-12-04T10:00:00.000Z] decision #3 keep\n[2026-12-04T10:00:01.000Z] docs alpha beta", false)

	h = searchHarness(t)
	base := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	for i := range 25 {
		id := h.index(fmt.Sprintf("src%02d", i), store.Chunk{Title: "A", Content: "row"})
		h.exec("UPDATE sources SET indexed_at = ? WHERE id = ?", base.Add(time.Duration(i)*time.Second).Format("2006-01-02 15:04:05"), id)
	}
	out, _ := h.call("ctx_search", `{"queries":["a"],"sort":"timeline"}`)
	lines := strings.Split(out, "\n")
	ms := base.Add(19 * time.Second).UnixMilli()
	if len(lines) != 21 || lines[20] != fmt.Sprintf(`more: ctx_search({queries:["a"], scope:"worktree", sort:"timeline", after:%d})`, ms) {
		t.Fatalf("%d lines\n%s", len(lines), out)
	}
}

func TestSearchTimelineMemory(t *testing.T) {
	h := searchHarness(t)
	p := filepath.Join(h.Deps.Cfg.ProjectDir, "CLAUDE.md")
	if err := os.WriteFile(p, []byte("rule one\nrule two"), 0o644); err != nil {
		t.Fatal(err)
	}
	mtime := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	wantReply(t, h, `{"queries":["a"],"sort":"timeline"}`, "[2026-12-04T09:00:00.000Z] memory project/CLAUDE.md rule one", false)
	wantReply(t, h, `{"queries":["a"],"sort":"timeline","scope":"session"}`, `No hits in scope "session" across 0 source(s).`, false)
}

func TestSearchSessionEvents(t *testing.T) {
	h := searchHarness(t)
	h.events("s1", "", store.Event{Type: "t", Category: "x", Priority: 2, Data: "one"}, store.Event{Type: "t", Category: "x", Priority: 2, Data: "two"})
	h.events("s1", "", store.Event{Type: "t", Category: "decision", Priority: 2, Data: "keep\nmore"})
	wantReply(t, h, `{"queries":["keep"],"source":"session-events"}`, "Query \"keep\":\ndecision #3: keep\nmore", false)
}

// Ranking spec §8: session-events search is unchanged, so an event hit found by
// two queries is printed for both, never as Same as above.
func TestSearchSessionEventsNoDedupe(t *testing.T) {
	h := searchHarness(t)
	h.events("s1", "", store.Event{Type: "t", Category: "decision", Priority: 2, Data: "keep both"})
	wantReply(t, h, `{"queries":["keep","both"],"source":"session-events"}`,
		"Query \"keep\":\ndecision #1: keep both\nQuery \"both\":\ndecision #1: keep both", false)
}

// PR 4 spec §8: scope:"session" narrows session events to this session.
func TestSearchSessionEventsScope(t *testing.T) {
	h := searchHarness(t)
	h.events("s1", "", store.Event{Type: "t", Category: "error", Priority: 2, Data: "boom mine"})
	h.events("s2", "", store.Event{Type: "t", Category: "error", Priority: 2, Data: "boom theirs"})
	out, _ := h.call("ctx_search", `{"queries":["boom"],"source":"session-events","scope":"session"}`)
	if !strings.Contains(out, "boom mine") || strings.Contains(out, "boom theirs") {
		t.Fatalf("scope session:\n%s", out)
	}
	out, _ = h.call("ctx_search", `{"queries":["boom"],"source":"session-events"}`)
	if !strings.Contains(out, "boom mine") || !strings.Contains(out, "boom theirs") {
		t.Fatalf("default scope:\n%s", out)
	}
	h.Deps.Session = func() string { return "" }
	out, _ = h.call("ctx_search", `{"queries":["boom"],"source":"session-events","scope":"session"}`)
	if strings.Contains(out, "boom mine") || strings.Contains(out, "boom theirs") {
		t.Fatalf("no session id:\n%s", out)
	}
}

func TestSearchStrict2b(t *testing.T) {
	h := searchHarness(t)
	wantReply(t, h, `{"queries":["a"],"limit":3}`, `ctx_search: Unknown field "limit". Fix: use "queries". Correct call: ctx_search({queries:["auth middleware"]})`, true)
}

// v2 names a hit by source and ord, so two chunks with one title never fold.
func TestSearchSameTitleChunks(t *testing.T) {
	h := searchHarness(t)
	h.index("docs", padded(store.Chunk{Title: "Output", Content: "alpha one"}, store.Chunk{Title: "Output", Content: "alpha two"})...)
	out, _ := h.call("ctx_search", `{"queries":["alpha"]}`)
	if !strings.Contains(out, "\ndocs #0: alpha one") || !strings.Contains(out, "\ndocs #1: alpha two") {
		t.Fatalf("%s", out)
	}
}

// hitLines groups the hit lines of label by the query block they are in.
func hitLines(out, label string) map[string][]string {
	res := map[string][]string{}
	q := ""
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "Query "):
			q, _ = strconv.Unquote(strings.TrimSuffix(strings.TrimPrefix(l, "Query "), ":"))
		case strings.HasPrefix(l, label+" #"):
			res[q] = append(res[q], l)
		}
	}
	return res
}

// padded returns cs plus one chunk of filler that matches no query word, so the
// source is big enough for the small-source cap not to bite.
func padded(cs ...store.Chunk) []store.Chunk {
	return append(cs, store.Chunk{Title: "pad", Content: strings.Repeat("filler ", 3000)})
}

func TestLeanHits(t *testing.T) {
	both := func(n int) []store.Chunk {
		var cs []store.Chunk
		for i := range n {
			cs = append(cs, store.Chunk{Title: fmt.Sprintf("b%d", i), Content: fmt.Sprintf("alpha beta both %d", i)})
		}
		return cs
	}
	only := func(n int) []store.Chunk {
		var cs []store.Chunk
		for i := range n {
			cs = append(cs, store.Chunk{Title: fmt.Sprintf("o%d", i), Content: fmt.Sprintf("alpha only %d", i)})
		}
		return cs
	}
	for _, c := range []struct {
		name  string
		cs    []store.Chunk
		query string
		want  int
	}{
		{"top full, 4th not", append(both(3), only(3)...), "alpha beta", 3},
		{"five full", both(6), "alpha beta", 5},
		{"top not full", only(6), "alpha gamma", 5},
	} {
		h := searchHarness(t)
		h.index("docs", padded(c.cs...)...)
		out, _ := h.call("ctx_search", `{"queries":["`+c.query+`"]}`)
		if got := len(hitLines(out, "docs")[c.query]); got != c.want {
			t.Errorf("%s: %d hit lines, want %d\n%s", c.name, got, c.want, out)
		}
		if c.want < 5 && !strings.Contains(out, "offset:"+strconv.Itoa(c.want)+"}") {
			t.Errorf("%s: no More: from %d\n%s", c.name, c.want, out)
		}
	}
}

func TestSameAsAbove(t *testing.T) {
	h := searchHarness(t)
	h.index("docs", padded(store.Chunk{Title: "a", Content: "alpha beta one"}, store.Chunk{Title: "b", Content: "alpha beta two"})...)
	h.index("other", padded(store.Chunk{Title: "c", Content: "alpha beta three"})...)
	out, _ := h.call("ctx_search", `{"queries":["alpha beta","beta alpha"]}`)
	i := strings.Index(out, `Query "beta alpha":`)
	if i < 0 {
		t.Fatal(out)
	}
	second := out[i:]
	if strings.Contains(second, "docs #") || strings.Contains(second, "other #") {
		t.Errorf("second block repeats a hit:\n%s", second)
	}
	same := regexp.MustCompile(`(?m)^Same as above: (.*)$`).FindStringSubmatch(second)
	if same == nil || strings.Count(second, "Same as above:") != 1 {
		t.Fatalf("no single Same as above line:\n%s", second)
	}
	parts := strings.Split(same[1], "; ")
	sort.Strings(parts)
	if strings.Join(parts, "; ") != "docs (chunk 0,1); other (chunk 0)" && strings.Join(parts, "; ") != "docs (chunk 1,0); other (chunk 0)" {
		t.Errorf("Same as above groups: %q", same[1])
	}
}

// A hit that the small-source cap left out of query 1 still shows in query 2.
func TestSameAsAboveSkippedEarlier(t *testing.T) {
	h := searchHarness(t)
	x := strings.Repeat("x", 280)
	h.index("docs",
		store.Chunk{Title: "a", Content: "alpha beta " + x},
		store.Chunk{Title: "b", Content: "alpha gamma " + x},
		store.Chunk{Title: "pad", Content: strings.Repeat("pad ", 100)})
	out, _ := h.call("ctx_search", `{"queries":["alpha","gamma"]}`)
	got := hitLines(out, "docs")
	if len(got["alpha"]) != 1 || !strings.HasPrefix(got["alpha"][0], "docs #0:") {
		t.Fatalf("alpha block:\n%s", out)
	}
	if len(got["gamma"]) != 1 || !strings.HasPrefix(got["gamma"][0], "docs #1:") || strings.Contains(out, "Same as above") {
		t.Fatalf("gamma block must show chunk 1 in full:\n%s", out)
	}
}

func TestSmallSourceCap(t *testing.T) {
	h := searchHarness(t)
	pad := func(w string, i int) string { return fmt.Sprintf("%s %d %s", w, i, strings.Repeat("y", 80)) }
	h.index("docs",
		store.Chunk{Title: "c0", Content: pad("alpha", 0)}, store.Chunk{Title: "c1", Content: pad("alpha", 1)},
		store.Chunk{Title: "c2", Content: pad("beta", 2)}, store.Chunk{Title: "c3", Content: pad("beta", 3)})
	out, _ := h.call("ctx_search", `{"queries":["alpha","beta"]}`)
	got := hitLines(out, "docs")
	if len(got["alpha"]) != 1 || len(got["beta"]) != 1 || !strings.HasPrefix(got["alpha"][0], "docs #0:") || !strings.HasPrefix(got["beta"][0], "docs #2:") {
		t.Fatalf("one hit per query:\n%s", out)
	}
	if !strings.HasSuffix(out, `More: ctx_search({queries:["alpha","beta"], scope:"worktree", offset:1})`) {
		t.Fatalf("hits left out stay behind one More: line:\n%s", out)
	}
}

// A source smaller than one hit line still shows its first hit in each query.
func TestSmallSourceCapEdges(t *testing.T) {
	h := searchHarness(t)
	h.index("documentation-source", store.Chunk{Title: "a", Content: "alpha 0"}, store.Chunk{Title: "b", Content: "alpha 1 beta"}, store.Chunk{Title: "c", Content: "beta 2"})
	out, _ := h.call("ctx_search", `{"queries":["alpha","beta"]}`)
	got := hitLines(out, "documentation-source")
	if len(got["alpha"]) != 1 || len(got["beta"]) != 1 {
		t.Fatalf("first hit of each query:\n%s", out)
	}
}

// The Same as above: line counts against outputCap like a hit line, and the
// More: reserve holds (known diff ranking:same-above-budget).
func TestSameAboveBudget(t *testing.T) {
	h := searchHarness(t)
	fence := func(word string, n int) string {
		return "```\n" + word + " " + strings.Repeat("x", n-len(word)-12) + "\n```"
	}
	label := func(w string, i int) string { return fmt.Sprintf("%s-%d-%s", w, i, strings.Repeat("l", 240)) }
	for i := range 5 {
		h.index(label("alpha", i), store.Chunk{Title: "a", Content: fence("alpha", 2040)})
	}
	for i := range 2 {
		h.index(label("gamma", i), store.Chunk{Title: "g", Content: fence("gamma", 1600+i*400)})
	}
	out, isErr := h.call("ctx_search", `{"queries":["alpha","gamma","alpha"]}`)
	if isErr || len(out) > outputCap {
		t.Fatalf("isError=%v, %d B > %d", isErr, len(out), outputCap)
	}
	lines := strings.Split(out, "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "Same as above: ") && (strings.Count(l, "(chunk") != 5 || !strings.HasSuffix(l, ")")) {
			t.Errorf("Same as above line cut: %q", l)
		}
	}
	last := lines[len(lines)-1]
	if strings.HasPrefix(last, "More: ") && !searchMoreLine.MatchString(last) {
		t.Errorf("More: line not intact: %q", last)
	}
	t.Logf("%d B, %d lines", len(out), len(lines))
}

// indexOther stores chunks under label in another worktree of the harness
// project and returns the source's handle.
func (h *harness) indexOther(label string, chunks ...store.Chunk) string {
	h.t.Helper()
	k := h.Deps.key()
	k.Worktree += "/wt2"
	r, err := h.Deps.Store.Index(k, label, chunks)
	if err != nil {
		h.t.Fatal(err)
	}
	return store.SourceHandle(r.SourceID)
}

// snapPair indexes label snap in the current worktree (A, phase=OLD) and in
// another worktree (B, phase=NEW) and returns their handles (spec 7a §2).
func snapPair(h *harness) (a, b string) {
	a = store.SourceHandle(h.index("snap", store.Chunk{Title: "snap", Content: "SNAPSHOT phase=OLD"}))
	b = h.indexOther("snap", store.Chunk{Title: "snap", Content: "SNAPSHOT phase=NEW"})
	return a, b
}

func TestSearchHandleProject(t *testing.T) {
	h := searchHarness(t)
	a, b := snapPair(h)
	for _, c := range []struct{ source, want, not string }{{a, "phase=OLD", "phase=NEW"}, {b, "phase=NEW", "phase=OLD"}} {
		out, _ := h.call("ctx_search", `{"queries":["SNAPSHOT"],"source":"`+c.source+`","scope":"project"}`)
		if !strings.Contains(out, c.want) || strings.Contains(out, c.not) {
			t.Errorf("source %s:\n%s", c.source, out)
		}
	}
	out, _ := h.call("ctx_search", `{"queries":["SNAPSHOT"],"source":"snap","scope":"project"}`)
	if !strings.Contains(out, "phase=OLD") || !strings.Contains(out, "phase=NEW") {
		t.Errorf("label:\n%s", out)
	}
}

// A handle of another worktree's source finds nothing in scope worktree,
// never the current worktree's source with the same label.
func TestSearchHandleOtherWorktree(t *testing.T) {
	h := searchHarness(t)
	_, b := snapPair(h)
	wantReply(t, h, `{"queries":["SNAPSHOT"],"source":"`+b+`"}`, `No hits in scope "worktree" across 1 source(s).`, false)
	c := h.indexOther("only-b", store.Chunk{Title: "c", Content: "SNAPSHOT elsewhere"})
	out, _ := h.call("ctx_search", `{"queries":["SNAPSHOT"],"source":"`+c+`"}`)
	if strings.Contains(out, "phase=") || strings.Contains(out, "elsewhere") || !strings.Contains(out, `is stored in scope "project"`) {
		t.Errorf("handle %s:\n%s", c, out)
	}
}

func TestSearchHandleTimeline(t *testing.T) {
	h := searchHarness(t)
	a, _ := snapPair(h)
	out, _ := h.call("ctx_search", `{"queries":[],"source":"`+a+`","sort":"timeline","scope":"project"}`)
	if !strings.Contains(out, "phase=OLD") || strings.Contains(out, "phase=NEW") {
		t.Errorf("timeline:\n%s", out)
	}
}

// A Read deny added after a file was indexed hides its text from ctx_search and
// ctx_batch; the page is filled with what is left.
func TestSearchLeavesOutDeniedSources(t *testing.T) {
	h := newHarness(t, nil)
	for i := range 6 {
		name := "secret" + strconv.Itoa(i) + ".txt"
		os.WriteFile(filepath.Join(h.Project, name), []byte("zebrafish zebrafish password"), 0o644)
		if out, isErr := h.call("ctx_index", args("path", name)); isErr {
			t.Fatal(out)
		}
	}
	os.WriteFile(filepath.Join(h.Project, "open.txt"), []byte("a zebrafish swims"), 0o644)
	h.call("ctx_index", args("path", "open.txt"))
	h.call("ctx_index", args("content", "zebrafish from a page", "source", "https://x.test/secret1.txt"))
	h.writeSettings("Read(secret*)")

	for _, a := range []string{`{"queries":["zebrafish"]}`, `{"queries":["zebrafish"],"sort":"timeline"}`} {
		out, isErr := h.call("ctx_search", a)
		if isErr || strings.Contains(out, "password") || !strings.Contains(out, "swims") || !strings.Contains(out, "from a page") || strings.Contains(out, "secret0") {
			t.Errorf("ctx_search %s: %q", a, out)
		}
	}
	out, _ := h.call("ctx_batch", `{"commands":["true"],"queries":["zebrafish"]}`)
	if strings.Contains(out, "password") || !strings.Contains(out, "swims") {
		t.Errorf("ctx_batch: %q", out)
	}
	for _, a := range []string{`{"queries":[""],"source":"secret0.txt"}`, `{"queries":["zebrafish"],"source":"secret0.txt","sort":"timeline"}`, `{"queries":[],"source":"s1"}`} {
		out, isErr := h.call("ctx_search", a)
		if !isErr || out != "File access blocked by security policy: path matches Read deny pattern secret*" {
			t.Errorf("ctx_search %s: %q", a, out)
		}
	}
	if out, _ := h.call("ctx_search", `{"queries":["zebrafish"],"source":"nope"}`); strings.Contains(out, `"secret`) || !strings.Contains(out, "open.txt") {
		t.Errorf("stored sources list: %q", out)
	}
}

// ctx_search hides a stored file exactly when reading it now is denied: a rule
// relative to a root does not match the dirs above it.
func TestSearchDenyFollowsReadRoots(t *testing.T) {
	old := t.TempDir() // a root the session no longer has
	os.MkdirAll(filepath.Join(old, "conf"), 0o755)
	os.WriteFile(filepath.Join(old, "conf", ".env"), []byte("zebrafish secret"), 0o644)
	h := newHarness(t, nil)
	above := filepath.Base(filepath.Dir(h.Project)) // a dir above the project
	os.WriteFile(filepath.Join(h.Project, "open.txt"), []byte("a zebrafish swims"), 0o644)
	h.call("ctx_index", args("path", "open.txt"))
	d, _ := newHarnessWith(t, nil, old)
	d.call("ctx_index", args("path", filepath.Join(old, "conf", ".env")))
	h.writeSettings("Read(" + above + "/**)")
	if out, _ := h.call("ctx_search", `{"queries":["zebrafish"]}`); !strings.Contains(out, "swims") {
		t.Errorf("a rule naming a dir above the project hid its file: %q", out)
	}
	d.writeSettings("Read(.env)")
	if out, _ := d.call("ctx_search", `{"queries":["zebrafish"]}`); strings.Contains(out, "secret") {
		t.Errorf("a file outside every root is not covered by its name: %q", out)
	}
}

// Labels are relative to the project as spelled.
func TestSearchDenyThroughLinkedProject(t *testing.T) {
	h := newHarness(t, nil)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(base, "deep", "er", "project")
	os.MkdirAll(real, 0o755)
	os.MkdirAll(filepath.Join(base, "other"), 0o755)
	os.WriteFile(filepath.Join(base, "other", "key.txt"), []byte("zebrafish secret"), 0o644)
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	h.Project, h.Deps.Cfg.ProjectDir, h.Deps.Cfg.WorktreeDir = link, link, link
	h.Deps.Cfg.Worktree = config.NormalizeProject(real)
	h.Deps.Policy = security.NewPolicy(link, h.Deps.Cfg.Home)
	os.MkdirAll(h.Deps.Cfg.ClaudeDir, 0o755)
	allow := `{"permissions":{"allow":["Read(/` + base + `/other/**)"]}}`
	os.WriteFile(filepath.Join(h.Deps.Cfg.ClaudeDir, "settings.json"), []byte(allow), 0o644)
	if out, isErr := h.call("ctx_index", args("path", filepath.Join(base, "other", "key.txt"))); isErr || !strings.Contains(out, "Label: ../other/key.txt") {
		t.Fatal(out)
	}
	h.writeSettings("Read(/" + base + "/other/**)")
	if out, _ := h.call("ctx_search", `{"queries":["zebrafish"]}`); strings.Contains(out, "secret") {
		t.Errorf("denied source shown: %q", out)
	}
}

// The source count of a zero-hit reply leaves out the hidden sources.
func TestZeroHitsCountLeavesOutDenied(t *testing.T) {
	h := newHarness(t, nil)
	for _, name := range []string{"open.txt", "secret.txt"} {
		os.WriteFile(filepath.Join(h.Project, name), []byte("heron"), 0o644)
		h.call("ctx_index", args("path", name))
	}
	h.writeSettings("Read(secret.txt)")
	if out, _ := h.call("ctx_search", `{"queries":["walrus"]}`); out != `No hits in scope "worktree" across 1 source(s).` {
		t.Errorf("zero hits: %q", out)
	}
}

// A query without accents shows the line it matched, in ctx_search and ctx_batch.
func TestRepliesShowAccentlessMatch(t *testing.T) {
	h := newHarness(t, nil)
	line := "LỖI bước 41: không kết nối được máy chủ"
	log := strings.Repeat("INFO step ok: compiled module in 10 ms\n", 40) + line + "\n"
	h.call("ctx_index", args("content", log, "source", "log"))
	got, isErr := h.call("ctx_search", args("queries", []string{"loi ket noi"}))
	if !strings.Contains(got, line) || isErr {
		t.Errorf("ctx_search: got %q (isError %v)", got, isErr)
	}
	got, isErr = h.call("ctx_batch", batchCall([]string{"true"}, []string{"loi ket noi"})) // a hit outside its own output
	if !strings.Contains(got, line) || isErr {
		t.Errorf("ctx_batch: got %q (isError %v)", got, isErr)
	}
}
