package store

import (
	"database/sql"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lang315/context-mode-go/internal/hookio"
)

// SearchOpts scopes a search. Project is always applied.
type SearchOpts struct {
	Project, Worktree, Session string
	Scope                      string // "session" | "worktree" | "project"; "" = "project"
	Source                     string // "" = all
	SourceExact                bool   // true: label = ?, false: label LIKE %x% ESCAPE '\'
	Limit                      int
	Offset                     int // skip this many hits of the tier-sorted pool
}

// SearchResult is one hit.
type SearchResult struct {
	Title, Content, Source string
	ContentType            ContentType
	Highlighted            string // content with \x02/\x03 markers, "" if none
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

var (
	porterStrip  = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`['"(){}\[\]*:^~]`) })
	trigramStrip = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`["'(){}\[\]*:^~]`) })
)

func jsFields(s string) []string { return strings.FieldsFunc(s, hookio.IsJSSpace) }

// dedupeTokens keeps the first spelling of case-insensitive duplicates (ST:77).
func dedupeTokens(tokens []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tokens {
		if k := strings.ToLower(t); !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out
}

// quoteOr drops stopwords (unless all are stopwords) and joins quoted terms
// with " OR ".
func quoteOr(words []string) string {
	var meaningful []string
	for _, w := range words {
		if !stopwords[strings.ToLower(w)] {
			meaningful = append(meaningful, w)
		}
	}
	if len(meaningful) == 0 {
		meaningful = words
	}
	for i, w := range meaningful {
		meaningful[i] = `"` + w + `"`
	}
	return strings.Join(meaningful, " OR ")
}

// SanitizeQuery builds the porter MATCH expression, OR mode (ST:90-111).
func SanitizeQuery(q string) string {
	q = strings.ReplaceAll(q, "\x00", "") // a NUL ends the MATCH string in SQLite
	var words []string
	for _, w := range jsFields(porterStrip().ReplaceAllString(q, " ")) {
		switch strings.ToUpper(w) {
		case "AND", "OR", "NOT", "NEAR":
			continue
		}
		words = append(words, w)
	}
	words = dedupeTokens(words)
	if len(words) == 0 {
		return `""`
	}
	return quoteOr(words)
}

// SanitizeTrigramQuery builds the trigram MATCH expression, OR mode; "" means
// skip the trigram search (ST:113-125).
func SanitizeTrigramQuery(q string) string {
	q = strings.ReplaceAll(q, "\x00", "")
	cleaned := hookio.JSTrim(trigramStrip().ReplaceAllString(q, ""))
	if u16len(cleaned) < 3 {
		return ""
	}
	var words []string
	for _, w := range jsFields(cleaned) {
		if u16len(w) >= 3 {
			words = append(words, w)
		}
	}
	words = dedupeTokens(words)
	if len(words) == 0 {
		return ""
	}
	return quoteOr(words)
}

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
	return where, args
}

// RankChunks scores the chunks of one source against query with the porter
// table: score = -bm25(chunks), higher is better. The terms are joined with
// OR, as v2's rankTexts does. Chunks with no match are absent; a query that
// sanitizes to nothing gives an empty map.
func (s *Store) RankChunks(sourceID int64, query string) (map[int64]float64, error) {
	scores := map[int64]float64{}
	match := SanitizeQuery(query)
	if match == `""` {
		return scores, nil
	}
	rows, err := s.db.Query("SELECT rowid, -bm25(chunks, 5.0, 1.0) FROM chunks WHERE chunks MATCH ? AND source_id = ?", match, sourceID)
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
