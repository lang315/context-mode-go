package store

import (
	"database/sql"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

const (
	typoMinLen  = 5 // a stem shorter than this is never corrected
	typoMaxDist = 2
)

// tokenizerDB is the in-memory database of tables with the store's tokenizer:
// q and v for queryStems, c and w for tokenMatches. It lives on its own
// connection, so the store's connection and read-only opens are untouched.
// The caller holds stemMu.
func (s *Store) tokenizerDB() (*sql.DB, error) {
	if s.stemDB != nil {
		return s.stemDB, nil
	}
	db, err := driver.Open("file::memory:", fts5.Register)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	const tok = ", tokenize = '" + ftsTokenize + "')"
	if _, err := db.Exec("CREATE VIRTUAL TABLE q USING fts5(body" + tok + "; CREATE VIRTUAL TABLE v USING fts5vocab(q, 'row'); " +
		"CREATE TABLE c(body); CREATE VIRTUAL TABLE w USING fts5(body, content='c'" + tok); err != nil {
		db.Close()
		return nil, err
	}
	s.stemDB = db
	return db, nil
}

// queryStems is the store tokenizer's terms for q (porter stems, ascending),
// read from an in-memory FTS5 table with the same tokenizer, as v2's queryStems
// does. The table is built once and refilled per call.
func (s *Store) queryStems(q string) ([]string, error) {
	s.stemMu.Lock()
	defer s.stemMu.Unlock()
	if _, err := s.tokenizerDB(); err != nil {
		return nil, err
	}
	if _, err := s.stemDB.Exec("DELETE FROM q"); err != nil {
		return nil, err
	}
	if _, err := s.stemDB.Exec("INSERT INTO q (body) VALUES (?)", q); err != nil {
		return nil, err
	}
	rows, err := s.stemDB.Query("SELECT term FROM v ORDER BY term")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// correctTerms is v2's typoTerms (U:store/fts.ts:297-349). Each query stem of
// 5 or more characters that is not a term of chunks_vocab takes the nearest
// vocabulary term within 2 edits (ties: more documents, then the smaller
// term). It returns the quoted prefix terms and true when a stem changed.
func (s *Store) correctTerms(words []string) ([]string, bool, error) {
	stems, err := s.queryStems(strings.Join(words, " "))
	if err != nil || len(stems) == 0 {
		return nil, false, err
	}
	miss := make([]bool, len(stems))
	lo, hi, any := 1<<30, 0, false
	for i, st := range stems {
		var one int
		err := s.db.QueryRow("SELECT 1 FROM chunks_vocab WHERE term = ?", st).Scan(&one)
		if err != nil && err != sql.ErrNoRows {
			return nil, false, err
		}
		if err == sql.ErrNoRows && utf8.RuneCountInString(st) >= typoMinLen {
			miss[i], any = true, true
			n := len(utf16.Encode([]rune(st)))
			lo, hi = min(lo, n), max(hi, n)
		}
	}
	if !any {
		return nil, false, nil
	}
	type cand struct {
		term string
		u16  []uint16
		n    int // length(term): code points, as v2's r.n
		doc  int
	}
	rows, err := s.db.Query("SELECT term, doc FROM chunks_vocab WHERE length(term) BETWEEN ? AND ?", lo-typoMaxDist, hi+typoMaxDist)
	if err != nil {
		return nil, false, err
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if err := rows.Scan(&c.term, &c.doc); err != nil {
			rows.Close()
			return nil, false, err
		}
		c.u16 = utf16.Encode([]rune(c.term))
		c.n = utf8.RuneCountInString(c.term)
		cands = append(cands, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	changed := false
	var out []string
	for i, st := range stems {
		if !miss[i] {
			out = append(out, st)
			continue
		}
		su := utf16.Encode([]rune(st))
		bestD, bestDoc, best := typoMaxDist+1, 0, ""
		for _, c := range cands {
			if c.n < len(su)-typoMaxDist || c.n > len(su)+typoMaxDist {
				continue
			}
			d := levenshtein(su, c.u16)
			if d > typoMaxDist {
				continue
			}
			if best == "" || d < bestD || (d == bestD && (c.doc > bestDoc || (c.doc == bestDoc && c.term < best))) {
				best, bestD, bestDoc = c.term, d, c.doc
			}
		}
		if best != "" {
			out = append(out, best)
			changed = true
		}
	}
	if !changed {
		return nil, false, nil
	}
	for i, t := range out {
		out[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"*`
	}
	return out, true, nil
}
