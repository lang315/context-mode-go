package store

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lang315/context-mode-go/internal/config"
)

// TestReplay runs recorded ctx_search inputs against a copy of a real DB and
// writes a content-free summary (PR 6b spec §11). It is skipped unless
// REPLAY_DB (the DB file; it is copied, never opened in place), REPLAY_IN (the
// JSONL of tools/audit/ctx_search_inputs.py) and REPLAY_OUT are set:
//
//	REPLAY_DB=... REPLAY_IN=... REPLAY_OUT=out.json go test ./internal/store -run '^TestReplay$' -count=1
//
// It uses only SearchWithFallback, so the same file runs on the 6a tip. Run
// base and branch on the same DB snapshot.
func TestReplay(t *testing.T) {
	db, in, out := os.Getenv("REPLAY_DB"), os.Getenv("REPLAY_IN"), os.Getenv("REPLAY_OUT")
	if db == "" || in == "" || out == "" {
		t.Skip("REPLAY_DB, REPLAY_IN and REPLAY_OUT not all set")
	}
	sum, err := runReplay(t.TempDir(), db, in)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(sum)
	if err := os.WriteFile(out, b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("queries %d errors %d zero_hits %d mean_hits %.2f p50 %.1f ms p95 %.1f ms (timeline skipped %d)",
		sum.Queries, sum.Errors, sum.ZeroHits, sum.MeanHits, sum.P50Ms, sum.P95Ms, sum.Timeline)
}

type replaySummary struct {
	Queries  int        `json:"queries"`
	Errors   int        `json:"errors"`
	ZeroHits int        `json:"zero_hits"`
	MeanHits float64    `json:"mean_hits"`
	P50Ms    float64    `json:"p50_ms"`
	P95Ms    float64    `json:"p95_ms"`
	Timeline int        `json:"timeline_skipped"`
	Top5     [][][2]any `json:"top5"` // per query: (source label, ord) of the first 5 hits
}

func runReplay(dir, dbPath, inPath string) (*replaySummary, error) {
	cp := filepath.Join(dir, "replay.db")
	if err := copyFile(dbPath, cp); err != nil {
		return nil, err
	}
	s, err := Open(cp)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	keys, err := s.ProjectKeys()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(inPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sum := &replaySummary{}
	var times []float64
	hits := 0
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 1 {
			var c struct {
				Cwd, Session string
				Input        struct {
					Queries any
					Source  string
					Scope   string
					Sort    string
				}
			}
			if json.Unmarshal(line, &c) == nil {
				if c.Input.Sort == "timeline" {
					sum.Timeline++
				} else {
					var qs []string
					switch v := c.Input.Queries.(type) {
					case string:
						qs = []string{v}
					case []any:
						for _, q := range v {
							if str, ok := q.(string); ok {
								qs = append(qs, str)
							}
						}
					}
					id := config.Resolve(c.Cwd)
					scope := "project"
					if slices.Contains(keys, id.Key) {
						scope = "worktree"
					}
					o := SearchOpts{Project: id.Key, Worktree: id.Worktree, Session: c.Session, Scope: scope, Limit: 6}
					if c.Input.Source != "" {
						o.Source, o.SourceExact = c.Input.Source, true
					}
					for _, q := range qs {
						t0 := time.Now()
						res, err := s.SearchWithFallback(q, o)
						times = append(times, float64(time.Since(t0).Microseconds())/1000)
						sum.Queries++
						var top [][2]any
						if err != nil {
							sum.Errors++
						}
						if len(res) == 0 {
							sum.ZeroHits++
						}
						hits += len(res)
						for _, h := range res[:min(5, len(res))] {
							top = append(top, [2]any{h.Source, h.Ord})
						}
						sum.Top5 = append(sum.Top5, top)
					}
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if sum.Queries > 0 {
		sum.MeanHits = float64(hits) / float64(sum.Queries)
		slices.Sort(times)
		sum.P50Ms = times[len(times)*50/100]
		sum.P95Ms = times[min(len(times)-1, len(times)*95/100)]
	}
	return sum, nil
}

func copyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

// A temp DB and a 4-line JSONL give the expected counts: a hit, a zero-hit
// query, a string-typed queries field, and a timeline call that is skipped.
func TestReplaySynthetic(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	id := config.Resolve(proj)
	db := filepath.Join(dir, "src.db")
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Index(Key{Project: id.Key, Worktree: id.Worktree}, "docs", []Chunk{{Content: "gizmo handling notes"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	jl := filepath.Join(dir, "in.jsonl")
	lines := `{"id":"1","cwd":"` + proj + `","session":"s","input":{"queries":["gizmo","zzzqx"]}}
{"id":"2","cwd":"` + proj + `","session":"s","input":{"queries":"gizmo"}}
{"id":"3","cwd":"` + proj + `","session":"s","input":{"queries":["gizmo"],"sort":"timeline"}}
`
	if err := os.WriteFile(jl, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, err := runReplay(dir, db, jl)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Queries != 3 || sum.Errors != 0 || sum.ZeroHits != 1 || sum.Timeline != 1 || sum.MeanHits != 2.0/3 || len(sum.Top5) != 3 {
		t.Fatalf("summary %+v", sum)
	}
	if len(sum.Top5[0]) != 1 || sum.Top5[0][0] != [2]any{"docs", 0} {
		t.Fatalf("top5[0] = %v", sum.Top5[0])
	}
}
