package store

import (
	"database/sql"
	"slices"
	"strings"
	"unicode/utf16"
)

// shortcut: a body over this gets no tokenizer placement, only the literal
// one. The in-memory table's pages are never given back, and one unsplit
// paragraph can be megabytes. Split such chunks before raising it.
const tokenMatchMaxBytes = 64 << 10

// Snippet is the part of a hit's body to show (highlight). A term the chunk
// does not hold as typed is placed on the words the store tokenizer matches it
// to (porter stem, accents removed), as the search did (U:store/snippet.ts,
// #1523).
func (s *Store) Snippet(body, query string, maxBytes int) string {
	var match tokenMatch
	if len(body) <= tokenMatchMaxBytes {
		match = s.tokenMatches
	}
	return highlight(body, query, maxBytes, match)
}

// matchPositions fills pos for every term with no literal position: the starts
// of the row words that match it. hay is row, lower-cased where it can be.
func matchPositions(row, hay u16, terms []snippetTerm, pos [][]int, match tokenMatch) {
	var miss []int
	var texts []string
	for i, p := range pos {
		if len(p) == 0 {
			miss = append(miss, i)
			texts = append(texts, string(utf16.Decode(terms[i].text)))
		}
	}
	if len(miss) == 0 {
		return
	}
	var words []string // distinct, so the tokenizer reads each once
	starts := map[string][]int{}
	for p := 0; p < len(row); p++ {
		if !sIsAlnum(row[p]) {
			continue
		}
		e := p + 1
		for e < len(row) && sIsAlnum(row[e]) {
			e++
		}
		w := string(utf16.Decode(hay[p:e]))
		at, ok := starts[w]
		if !ok {
			words = append(words, w)
		}
		if len(at) < snippetMaxPositions {
			starts[w] = append(at, p)
		}
		p = e
	}
	for k, hits := range match(words, texts) {
		var ps []int
		for _, wi := range hits {
			ps = append(ps, starts[words[wi]]...)
		}
		slices.Sort(ps)
		pos[miss[k]] = ps[:min(len(ps), snippetMaxPositions)]
	}
}

// tokenMatches puts words in an in-memory FTS5 table as one row, one word per
// line, and asks highlight() which tokens each term, as one phrase, matches:
// the line of a mark is the word's index. An error only loses the placement,
// so it gives no matches.
func (s *Store) tokenMatches(words, terms []string) [][]int {
	s.stemMu.Lock()
	defer s.stemMu.Unlock()
	db, err := s.tokenizerDB()
	if err != nil {
		return nil
	}
	// w reads its text from c, so 'delete-all' empties it without a second
	// tokenizer pass.
	for _, q := range []string{"INSERT INTO w(w) VALUES ('delete-all')", "DELETE FROM c"} {
		if _, err := db.Exec(q); err != nil {
			return nil
		}
	}
	doc := strings.Join(words, "\n")
	for _, q := range []string{"INSERT INTO c(rowid, body) VALUES (1, ?)", "INSERT INTO w(rowid, body) VALUES (1, ?)"} {
		if _, err := db.Exec(q, doc); err != nil {
			return nil
		}
	}
	out := make([][]int, len(terms))
	for i, t := range terms {
		var marked sql.NullString // no row: no match
		if db.QueryRow("SELECT highlight(w, 0, char(2), '') FROM w WHERE w MATCH ?", `"`+strings.ReplaceAll(t, `"`, `""`)+`"`).Scan(&marked) != nil {
			continue
		}
		line := 0
		for _, r := range marked.String {
			switch {
			case r == '\n':
				line++
			case r == 2 && (len(out[i]) == 0 || out[i][len(out[i])-1] != line):
				out[i] = append(out[i], line)
			}
		}
	}
	return out
}
