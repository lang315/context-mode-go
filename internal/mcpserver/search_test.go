package mcpserver

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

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
	h.index("docs", chunks(7, "alpha")...)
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
	h.index("docs", chunks(7, "alpha beta")...)
	out, _ := h.call("ctx_search", `{"queries":["alpha","beta"]}`)
	if !strings.HasSuffix(out, "\nMore: ctx_search({queries:[\"alpha\",\"beta\"], scope:\"worktree\", offset:5})") || strings.Count(out, "More:") != 1 {
		t.Fatalf("%s", out)
	}
}

var searchMoreLine = regexp.MustCompile(`^More: ctx_search\(\{queries:(\[.*\]), scope:"worktree", offset:(\d+)\}\)$`)

func TestSearchCapCut(t *testing.T) {
	h := searchHarness(t)
	words := []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot"}
	body := strings.Join(words, " ") + " " + strings.Repeat("x", 750)
	h.index("docs", chunks(7, body)...)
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
		case strings.HasPrefix(l, "docs #"):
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
	if _, err := h.Deps.Store.IndexBashOutput(h.Deps.key(), "bash:t1", raw, store.ChunkPlainText(raw, 20), 1, 1); err != nil {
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
	h.index(long, chunks(7, "alpha")...)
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
	h.index("docs", store.Chunk{Title: "Output", Content: "alpha one"}, store.Chunk{Title: "Output", Content: "alpha two"})
	out, _ := h.call("ctx_search", `{"queries":["alpha"]}`)
	if !strings.Contains(out, "\ndocs #0: alpha one") || !strings.Contains(out, "\ndocs #1: alpha two") {
		t.Fatalf("%s", out)
	}
}
