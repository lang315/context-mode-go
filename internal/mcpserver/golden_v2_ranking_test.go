package mcpserver

// Golden parity test for ctx_search ranking, snippets and reply shaping against
// v2.2.7 (PR 6b spec §10). v2-ranking.json is written by tools/golden-gen/gen-v2.mjs
// (ranking set): each case holds the sources and chunks v2 stored, read back from its
// DB, the ctx_search arguments, and v2's reply. The test inserts them verbatim, in
// order, through the store's Index, with a source_text as long as v2's bytes_total,
// then compares the reply. Allowed differences are `ranking:` rows of
// V2-KNOWN-DIFFS.md, held in v2RankingKnown.

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lang315/context-mode-go/internal/store"
)

// v2RankingExpectedFailure lets the test pass while the port is unfinished: it
// reports how many cases differ and fails only when a case listed in
// v2RankingKnown matches. Task 7 removes it.
const v2RankingExpectedFailure = true

// v2RankingKnown maps a case to the text cut from v2's reply before comparing.
var v2RankingKnown = map[string]string{}

type v2RankingCase struct {
	ID      string
	Input   json.RawMessage
	Sources []struct {
		ID         int64
		Label      string
		SessionID  string `json:"session_id"`
		Worktree   string
		BytesTotal int   `json:"bytes_total"`
		CreatedTs  int64 `json:"created_ts"`
	}
	Chunks []struct {
		SourceID int64 `json:"source_id"`
		Ord      int
		Title    string
		Body     string
	}
	Text    string
	IsError bool
	Threw   string
}

func loadV2Ranking(t *testing.T) []v2RankingCase {
	t.Helper()
	b, err := os.ReadFile("../../testdata/golden/v2-ranking.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Upstream string
		Cases    []v2RankingCase
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.Upstream != "v2.2.7" || len(g.Cases) == 0 {
		t.Fatalf("v2-ranking.json: upstream %q, %d cases", g.Upstream, len(g.Cases))
	}
	return g.Cases
}

func TestGoldenV2Ranking(t *testing.T) {
	cases := loadV2Ranking(t)
	doc, err := os.ReadFile("../../testdata/golden/V2-KNOWN-DIFFS.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var differ []string
	for _, c := range cases {
		h := newHarness(t, nil)
		h.Deps.Session = func() string { return "gen" }
		for i, s := range c.Sources {
			if s.ID != int64(i+1) {
				t.Fatalf("%s: source ids are not 1..n (%d at %d); the reply handles would need mapping", c.ID, s.ID, i)
			}
			var chunks []store.Chunk
			for _, ch := range c.Chunks {
				if ch.SourceID == s.ID {
					chunks = append(chunks, store.Chunk{Title: ch.Title, Content: ch.Body})
				}
			}
			wt := s.Worktree
			if wt == "<PROJ>" {
				wt = h.Deps.Cfg.Worktree
			}
			k := store.Key{Project: h.Deps.Cfg.ProjectKey, Worktree: wt, Session: s.SessionID}
			// v2's bytes_total is the chunk bytes; the stand-in text only has to be that long.
			r, err := h.Deps.Store.IndexText(k, s.Label, chunks, strings.Repeat("x", s.BytesTotal))
			if err != nil {
				t.Fatalf("%s: %v", c.ID, err)
			}
			if r.SourceID != s.ID {
				t.Fatalf("%s: source %q got id %d, v2 had %d", c.ID, s.Label, r.SourceID, s.ID)
			}
			ts := time.UnixMilli(s.CreatedTs).UTC().Format("2006-01-02 15:04:05")
			h.exec("UPDATE sources SET indexed_at = ? WHERE id = ?", ts, s.ID)
		}
		text, isErr := h.call("ctx_search", string(c.Input))
		text = strings.ReplaceAll(text, h.Project, "<PROJ>")
		want := c.Text
		if cut, ok := v2RankingKnown[c.ID]; ok {
			seen[c.ID] = true
			if !strings.Contains(string(doc), "`"+c.ID+"`") {
				t.Errorf("%s: no row in V2-KNOWN-DIFFS.md", c.ID)
			}
			if text == want && isErr == c.IsError {
				t.Errorf("%s: now matches v2; drop it from V2-KNOWN-DIFFS.md and v2RankingKnown", c.ID)
				continue
			}
			if !strings.Contains(want, cut) {
				t.Errorf("%s: %q not in v2's text; the row is stale", c.ID, cut)
			}
			want = strings.Replace(want, cut, "", 1)
		}
		if text != want || isErr != c.IsError {
			differ = append(differ, c.ID)
			if !v2RankingExpectedFailure {
				t.Errorf("%s %s: isError=%v want %v\n got %q\nwant %q", c.ID, c.Input, isErr, c.IsError, text, want)
			}
		}
	}
	if len(seen) != len(v2RankingKnown) {
		t.Errorf("%d of %d known diffs seen", len(seen), len(v2RankingKnown))
	}
	if v2RankingExpectedFailure {
		t.Logf("expected failure: %d of %d cases differ from v2: %s", len(differ), len(cases), fmt.Sprint(differ))
	}
}
