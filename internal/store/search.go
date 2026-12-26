package store

import (
	"database/sql"
	"strings"
	"time"

	"github.com/lang315/context-mode-go/internal/hookio"
)

// SearchOpts scopes a search. Project is always applied.
type SearchOpts struct {
	Project, Worktree, Session string
	Scope                      string  // "session" | "worktree" | "project"; "" = "project"
	Source                     string  // "" = all
	SourceExact                bool    // true: label = ?, false: label LIKE %x% ESCAPE '\'
	SourceID                   int64   // non-zero: that source only, set for a handle (spec 7a §2)
	Exclude                    []int64 // source ids left out
	Limit                      int
	Offset                     int // skip this many hits of the tier-sorted pool
}

// SearchResult is one hit.
type SearchResult struct {
	Title, Content, Source string
	ContentType            ContentType
	Rank                   float64
	IndexedAt              time.Time
	ChunkID                int64 // chunks rowid (a trigram hit has the same rowid)
	SourceID               int64
	Ord                    int   // 0-based chunk position in its source, by rowid
	Full                   bool  // the chunk matches every query term
	SourceBytes            int64 // bytes_total: the chunk bytes of the hit's source
	worktree, session      string
	firstChunk             sql.NullInt64 // sources.first_chunk of the hit's source
	chunkCount             int           // sources.chunk_count of the hit's source
}

// scopeWhere is the sources filter of a scope (upstream surface plan Task 3):
// session matches k.Session only when it is known, worktree matches k.Worktree
// and rows an old binary wrote with worktree ”, project adds nothing. col
// prefixes the column names ("sources." or "").
func scopeWhere(col, scope string, k Key) (string, []any) {
	switch scope {
	case "session":
		return " AND " + col + "session_id = ? AND ? <> ''", []any{k.Session, k.Session}
	case "worktree":
		return " AND " + col + "worktree IN (?, '')", []any{k.Worktree}
	}
	return "", nil
}

// rrfK: standard RRF constant (ST:1304).
const rrfK = 60

func jsFields(s string) []string { return strings.FieldsFunc(s, hookio.IsJSSpace) }

// likeParam escapes LIKE metacharacters for ESCAPE '\' (ST:1160-1173).
func likeParam(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// scopeSQL is the shared WHERE tail and its args (after the MATCH arg).
func scopeSQL(o SearchOpts) (string, []any) {
	where, args := scopeWhere("sources.", o.Scope, Key{Project: o.Project, Worktree: o.Worktree, Session: o.Session})
	where = " AND sources.project = ?" + where
	args = append([]any{o.Project}, args...)
	if o.Source != "" {
		if o.SourceExact {
			where += " AND sources.label = ?"
			args = append(args, o.Source)
		} else {
			where += ` AND sources.label LIKE ? ESCAPE '\'`
			args = append(args, likeParam(o.Source))
		}
	}
	if o.SourceID != 0 {
		where += " AND sources.id = ?"
		args = append(args, o.SourceID)
	}
	not, nargs := notIn("sources.id", o.Exclude)
	return where + not, append(args, nargs...)
}

// RankChunks scores the chunks of one source against query with the porter
// table: score = -bm25(chunks), higher is better. The terms are joined with
// OR, as v2's rankTexts does. Chunks with no match are absent; a query that
// has no term gives an empty map.
func (s *Store) RankChunks(sourceID int64, query string) (map[int64]float64, error) {
	scores := map[int64]float64{}
	match := buildMatch(query).Porter
	if match == "" {
		return scores, nil
	}
	var first sql.NullInt64
	var count int
	if err := s.db.QueryRow("SELECT first_chunk, chunk_count FROM sources WHERE id = ?", sourceID).Scan(&first, &count); err != nil {
		if err == sql.ErrNoRows {
			return scores, nil
		}
		return nil, err
	}
	cf, cargs := chunkFilter(first, count, sourceID)
	rows, err := s.db.Query("SELECT rowid, -bm25(chunks, 1.0, 1.0) FROM chunks WHERE chunks MATCH ? AND "+cf, append([]any{match}, cargs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var score float64
		if err := rows.Scan(&id, &score); err != nil {
			return nil, err
		}
		scores[id] = score
	}
	return scores, rows.Err()
}
