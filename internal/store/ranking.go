package store

import (
	"cmp"
	"database/sql"
	"math"
	"slices"
	"strings"
	"time"
)

// defaultSearchLimit: the hits SearchWithFallback returns when Limit is 0.
const defaultSearchLimit = 3

// rawSuffix marks the raw body of an HTML page; a search with no Source skips it.
const rawSuffix = " (raw)"

// rankRow is one hit of a ranked list: ids and the score only, as v2 selects
// them. Bodies are loaded for the page.
type rankRow struct {
	rid, sourceID     int64
	session, worktree string
	full              bool
	score             float64
}

// porterMatchSQL is v2's PORTER_MATCH: every chunk that matches the OR form,
// with bm25 (title 1.0, content 1.0) and whether it also matches the AND form.
// Arguments: all, match, then scopeSQL's, then the raw flag.
const porterMatchSQL = `SELECT chunks.rowid AS rid, chunks.source_id AS source_id, sources.session_id AS session_id,
  sources.worktree AS worktree, sources.indexed_at AS indexed_at, bm25(chunks, 1.0, 1.0) AS bm,
  (chunks.rowid IN (SELECT rowid FROM chunks WHERE chunks MATCH ?)) AS full
FROM chunks JOIN sources ON sources.id = chunks.source_id
WHERE chunks MATCH ?`

// porterOrder is v2's PORTER_ORDER, with cmgo's guards: no session tier without
// a session, no worktree tier without a worktree (rows of an older binary, with
// worktree ”, count as the worktree).
const porterOrder = ` ORDER BY (session_id = ? AND ? <> '') DESC, (? <> '' AND (worktree = ? OR worktree = '')) DESC, full DESC, score DESC, source_id DESC, rid ASC`

// porterSQL returns the porter list statement for scope.
func porterSQL(match, scope string) string {
	if scope == "session" || scope == "worktree" {
		return "WITH m AS (" + match + ") SELECT rid, source_id, session_id, worktree, full, -bm AS score FROM m" + porterOrder
	}
	return "WITH m AS (" + match + "), r AS (SELECT *, ROW_NUMBER() OVER (ORDER BY full DESC, bm ASC, source_id DESC, rid ASC) AS rank_a, " +
		"ROW_NUMBER() OVER (ORDER BY indexed_at DESC, source_id DESC, rid ASC) AS rank_b FROM m) " +
		"SELECT rid, source_id, session_id, worktree, full, 1.0 / (60 + rank_a) + 1.0 / (60 + rank_b) AS score FROM r" + porterOrder
}

// trigramSQL is v2's TRI_RANK: the substring list in bm25 order. A hit joins
// chunks on its rowid and source_id, so a mismatched pair is dropped (6a spec §2.4).
const trigramSQL = `SELECT chunks.rowid, chunks.source_id, sources.session_id, sources.worktree
FROM chunks_trigram JOIN chunks ON chunks.rowid = chunks_trigram.rowid AND chunks.source_id = chunks_trigram.source_id
JOIN sources ON sources.id = chunks.source_id
WHERE chunks_trigram MATCH ?%s
ORDER BY bm25(chunks_trigram, 1.0, 1.0) ASC, chunks.source_id DESC, chunks.rowid ASC`

// SearchWithFallback is v2's ftsQuery (U:store/fts.ts): the porter list and the
// trigram list, each with every match and no LIMIT, fused by reciprocal rank,
// sorted by tier, `full` and score, then cut to the page; bodies are read for
// the page only.
func (s *Store) SearchWithFallback(query string, o SearchOpts) ([]SearchResult, error) {
	if o.Limit <= 0 {
		o.Limit = defaultSearchLimit
	}
	m := buildMatch(query)
	if m.Porter == "" {
		return nil, nil
	}
	where, scopeArgs := scopeSQL(o)
	raw := 0
	if o.Source != "" {
		raw = 1
	}
	where += " AND (? = 1 OR substr(sources.label, -" + "6" + ") <> '" + rawSuffix + "')"
	scopeArgs = append(scopeArgs, raw)

	porter := func(or, and string) ([]rankRow, error) {
		args := append([]any{and, or}, scopeArgs...)
		args = append(args, o.Session, o.Session, o.Worktree, o.Worktree)
		return s.rankList(porterSQL(porterMatchSQL+where, o.Scope), args, true)
	}
	pList, err := porter(m.Porter, m.All)
	if err != nil {
		return nil, err
	}
	// No porter hit: typo correction from the index vocabulary, then the porter pass again.
	if len(pList) == 0 {
		terms := searchTerms(query)
		words := make([]string, len(terms))
		for i, t := range terms {
			words[i] = strings.ReplaceAll(t[1:len(t)-2], `""`, `"`)
		}
		fixed, changed, err := s.correctTerms(words)
		if err != nil {
			return nil, err
		}
		if changed {
			if pList, err = porter(strings.Join(fixed, " OR "), strings.Join(fixed, " ")); err != nil {
				return nil, err
			}
		}
	}
	var tList []rankRow
	if m.Trigram != "" {
		args := append([]any{m.Trigram}, scopeArgs...)
		tList, err = s.rankList(strings.Replace(trigramSQL, "%s", where, 1), args, false)
		if err != nil {
			return nil, err
		}
	}

	type fused struct {
		r    rankRow
		s    float64
		p    int
		tier int
	}
	byRid := map[int64]*fused{}
	var order []*fused
	for i, r := range pList {
		e := &fused{r: r, s: 1 / float64(rrfK+i+1), p: i}
		byRid[r.rid] = e
		order = append(order, e)
	}
	for i, r := range tList {
		if e := byRid[r.rid]; e != nil {
			e.s += 1 / float64(rrfK+i+1)
			continue
		}
		e := &fused{r: r, s: 1 / float64(rrfK+i+1), p: math.MaxInt}
		byRid[r.rid] = e
		order = append(order, e)
	}
	for _, e := range order {
		if o.Session != "" && e.r.session == o.Session {
			e.tier += 2
		}
		if o.Worktree != "" && (e.r.worktree == o.Worktree || e.r.worktree == "") {
			e.tier++
		}
	}
	slices.SortFunc(order, func(a, b *fused) int {
		if c := cmp.Compare(b.tier, a.tier); c != 0 {
			return c
		}
		if a.r.full != b.r.full {
			if a.r.full {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.s, a.s), cmp.Compare(a.p, b.p), cmp.Compare(b.r.sourceID, a.r.sourceID), cmp.Compare(a.r.rid, b.r.rid))
	})
	if o.Offset >= len(order) {
		return nil, nil
	}
	page := order[o.Offset:min(len(order), o.Offset+o.Limit)]
	rows := make([]rankRow, len(page))
	scores := make([]float64, len(page))
	for i, e := range page {
		rows[i], scores[i] = e.r, e.s
	}
	return s.pageRows(rows, scores)
}

// rankList runs a list statement. withFull: the statement also selects full and score.
func (s *Store) rankList(q string, args []any, withFull bool) ([]rankRow, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rankRow
	for rows.Next() {
		var r rankRow
		if withFull {
			var full int
			if err := rows.Scan(&r.rid, &r.sourceID, &r.session, &r.worktree, &full, &r.score); err != nil {
				return nil, err
			}
			r.full = full == 1
		} else if err := rows.Scan(&r.rid, &r.sourceID, &r.session, &r.worktree); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// pageRows loads the chunk text, source label and sizes of the page rows.
func (s *Store) pageRows(rows []rankRow, scores []float64) ([]SearchResult, error) {
	marks := strings.TrimSuffix(strings.Repeat("?,", len(rows)), ",")
	args := make([]any, len(rows))
	for i, r := range rows {
		args[i] = r.rid
	}
	type body struct {
		title, content, ct, label, at string
		first                         sql.NullInt64
		count                         int
	}
	got := map[int64]body{}
	rs, err := s.db.Query("SELECT chunks.rowid, chunks.title, chunks.content, chunks.content_type, sources.label, sources.indexed_at, sources.first_chunk, sources.chunk_count "+
		"FROM chunks JOIN sources ON sources.id = chunks.source_id WHERE chunks.rowid IN ("+marks+")", args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var id int64
		var b body
		if err := rs.Scan(&id, &b.title, &b.content, &b.ct, &b.label, &b.at, &b.first, &b.count); err != nil {
			return nil, err
		}
		got[id] = b
	}
	if err := rs.Err(); err != nil {
		return nil, err
	}
	sizes := map[int64]int64{}
	out := make([]SearchResult, 0, len(rows))
	for i, r := range rows {
		b, ok := got[r.rid]
		if !ok {
			continue
		}
		size, ok := sizes[r.sourceID]
		if !ok {
			where, wargs := chunkFilter(b.first, b.count, r.sourceID)
			if err := s.db.QueryRow("SELECT COALESCE(SUM(length(CAST(content AS BLOB))), 0) FROM chunks WHERE "+where, wargs...).Scan(&size); err != nil {
				return nil, err
			}
			sizes[r.sourceID] = size
		}
		res := SearchResult{
			Title: b.title, Content: b.content, Source: b.label, ContentType: ContentType(b.ct),
			Rank: -scores[i], ChunkID: r.rid, SourceID: r.sourceID, Full: r.full, SourceBytes: size,
			worktree: r.worktree, session: r.session, firstChunk: b.first, chunkCount: b.count,
		}
		res.IndexedAt, _ = time.Parse(sqliteTime, b.at)
		out = append(out, res)
	}
	return s.withOrd(out)
}
