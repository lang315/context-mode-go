package store

import (
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Key says where a source row belongs. Every writer fills all three.
type Key struct{ Project, Worktree, Session string }

// replaceSource deletes the source with k's (project, worktree) and label,
// with its chunks; its source_text row goes with it (trigger).
func replaceSource(tx *sql.Tx, k Key, label string) error {
	ids := "SELECT id FROM sources WHERE project = ? AND worktree = ? AND label = ?"
	for _, q := range []string{
		"DELETE FROM chunks WHERE source_id IN (" + ids + ")",
		"DELETE FROM chunks_trigram WHERE source_id IN (" + ids + ")",
		"DELETE FROM sources WHERE project = ? AND worktree = ? AND label = ?",
	} {
		if _, err := tx.Exec(q, k.Project, k.Worktree, label); err != nil {
			return err
		}
	}
	return nil
}

// IndexResult reports one Index call.
type IndexResult struct {
	SourceID                int64
	Label                   string
	TotalChunks, CodeChunks int
	Sections                []Section
}

// Section is one chunk in the "## Indexed Sections" list.
type Section struct {
	Title string
	Bytes int
}

// Source is one row of sources.
type Source struct {
	ID                         int64
	Label                      string
	ChunkCount, CodeChunkCount int
	IndexedAt                  time.Time
	FirstChunk                 sql.NullInt64 // rowid of the first chunk; NULL when unknown
}

// optimizeEvery: ContentStore.OPTIMIZE_EVERY (ST:463).
const optimizeEvery = 50

var vocabSplit = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`[^\p{L}\p{N}_-]+`) })

// vocabWords: lowercase, split on [^\p{L}\p{N}_-]+, keep words of at least 3
// chars that are not stopwords; unique, in first-seen order (ST:1675-1681).
func vocabWords(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range vocabSplit().Split(strings.ToLower(text), -1) {
		if u16len(w) >= 3 && !stopwords[w] && !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// Index replaces the (project, worktree, label) source with chunks in one transaction
// and adds their words to the vocabulary. Port of #insertChunks
// (ST:1085-1143). Vocabulary comes from the chunk contents because the raw
// text is not passed in.
func (s *Store) Index(k Key, label string, chunks []Chunk) (IndexResult, error) {
	return s.index(k, func(*sql.Tx) (string, error) { return label, nil }, chunks, "")
}

// IndexText is Index plus a source_text row holding text when text is not
// "", in the same transaction, so an ordered read gives text back byte for
// byte (upstream index spec §5). A replaced source drops its old text through
// the sources delete trigger.
func (s *Store) IndexText(k Key, label string, chunks []Chunk, text string) (IndexResult, error) {
	return s.index(k, func(*sql.Tx) (string, error) { return label, nil }, chunks, text)
}

// IndexSerial is Index under the label prefix+n, n being 1 + the largest
// integer of a prefix label in k's project. n is picked inside the write
// transaction (immediate, see Open), so concurrent calls, from this or
// another process, never share a label. IndexResult.Label is the label.
func (s *Store) IndexSerial(k Key, prefix string, chunks []Chunk) (IndexResult, error) {
	return s.index(k, func(tx *sql.Tx) (string, error) {
		n, err := nextLabelSerial(tx, k.Project, prefix)
		return prefix + strconv.Itoa(n), err
	}, chunks, "")
}

// index is IndexText with the label computed by labelOf inside the transaction.
func (s *Store) index(k Key, labelOf func(*sql.Tx) (string, error), chunks []Chunk, text string) (IndexResult, error) {
	res := IndexResult{TotalChunks: len(chunks)}
	for _, c := range chunks {
		if c.HasCode {
			res.CodeChunks++
		}
		res.Sections = append(res.Sections, Section{Title: c.Title, Bytes: len(c.Content)})
	}

	tx, err := s.db.Begin()
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	label, err := labelOf(tx)
	if err != nil {
		return res, err
	}
	res.Label = label
	if err := replaceSource(tx, k, label); err != nil {
		return res, err
	}
	id, added, err := insertSource(tx, k, label, "", chunks, true)
	if err != nil {
		return res, err
	}
	res.SourceID = id
	if text != "" {
		if _, err := tx.Exec("INSERT INTO source_text (source_id, body) VALUES (?, ?)", id, text); err != nil {
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}

	s.mu.Lock()
	if added > 0 { // new words can change fuzzy answers (ST:1694)
		s.fuzzyKeys, s.fuzzyVals = nil, map[string]string{}
	}
	s.indexCalls++
	optimize := s.indexCalls%optimizeEvery == 0
	s.mu.Unlock()
	if optimize { // best effort, like #optimizeFTS (ST:1661)
		s.db.Exec("INSERT INTO chunks(chunks) VALUES('optimize')")
		s.db.Exec("INSERT INTO chunks_trigram(chunks_trigram) VALUES('optimize')")
	}
	return res, nil
}

// insertSource writes one sources row, its chunks in both FTS tables and,
// when vocab is true, their words, inside tx. indexedAt "" means
// datetime('now'). It returns the source id and the number of new
// vocabulary words.
func insertSource(tx *sql.Tx, k Key, label, indexedAt string, chunks []Chunk, vocab bool) (int64, int64, error) {
	code := 0
	contents := make([]string, len(chunks))
	for i, c := range chunks {
		if c.HasCode {
			code++
		}
		contents[i] = c.Content
	}
	r, err := tx.Exec("INSERT INTO sources (project, worktree, session_id, label, chunk_count, code_chunk_count, indexed_at) VALUES (?, ?, ?, ?, ?, ?, COALESCE(NULLIF(?, ''), datetime('now')))",
		k.Project, k.Worktree, k.Session, label, len(chunks), code, indexedAt)
	if err != nil {
		return 0, 0, err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return 0, 0, err
	}
	ids := make([]int64, len(chunks))
	for _, table := range []string{"chunks", "chunks_trigram"} {
		q := "INSERT INTO " + table + " (title, content, source_id, content_type) VALUES (?, ?, ?, ?)"
		if table == "chunks_trigram" {
			q = "INSERT INTO chunks_trigram (rowid, title, content, source_id, content_type) VALUES (?, ?, ?, ?, ?)"
		}
		stmt, err := tx.Prepare(q)
		if err != nil {
			return 0, 0, err
		}
		for i, c := range chunks {
			ct := Prose
			if c.HasCode {
				ct = Code
			}
			args := []any{c.Title, c.Content, id, string(ct)}
			if table == "chunks_trigram" {
				args = append([]any{ids[i]}, args...)
			}
			r, err := stmt.Exec(args...)
			if err != nil {
				stmt.Close()
				return 0, 0, err
			}
			if table == "chunks" {
				if ids[i], err = r.LastInsertId(); err != nil {
					stmt.Close()
					return 0, 0, err
				}
			}
		}
		stmt.Close()
	}
	if len(chunks) > 0 {
		if _, err := tx.Exec("UPDATE sources SET first_chunk = ? WHERE id = ?", ids[0], id); err != nil {
			return 0, 0, err
		}
	}
	var added int64
	if !vocab {
		return id, 0, nil
	}
	if words := vocabWords(strings.Join(contents, "\n")); len(words) > 0 {
		stmt, err := tx.Prepare("INSERT OR IGNORE INTO vocabulary (word) VALUES (?)")
		if err != nil {
			return 0, 0, err
		}
		for _, w := range words {
			r, err := stmt.Exec(w)
			if err != nil {
				stmt.Close()
				return 0, 0, err
			}
			n, _ := r.RowsAffected()
			added += n
		}
		stmt.Close()
	}
	return id, added, nil
}

// SourceByLabel returns the (project, label) source, or nil if missing.
func (s *Store) SourceByLabel(project, label string) (*Source, error) {
	var src Source
	var at string
	err := s.db.QueryRow("SELECT id, label, chunk_count, code_chunk_count, indexed_at, first_chunk FROM sources WHERE project = ? AND label = ?",
		project, label).Scan(&src.ID, &src.Label, &src.ChunkCount, &src.CodeChunkCount, &at, &src.FirstChunk)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	src.IndexedAt, err = time.Parse(sqliteTime, at)
	return &src, err
}

// ChunkCount is the number of chunks indexed for project.
func (s *Store) ChunkCount(project string) (int, error) {
	var n int
	err := s.db.QueryRow("SELECT COALESCE(SUM(chunk_count), 0) FROM sources WHERE project = ?", project).Scan(&n)
	return n, err
}

// StoredChunk is one chunks row of a source.
type StoredChunk struct {
	ID             int64 // chunks rowid
	Title, Content string
}

// SourceChunks returns the chunks of a source in rowid order.
func (s *Store) SourceChunks(sourceID int64) ([]StoredChunk, error) {
	rows, err := s.db.Query("SELECT rowid, title, content FROM chunks WHERE source_id = ? ORDER BY rowid", sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredChunk
	for rows.Next() {
		var c StoredChunk
		if err := rows.Scan(&c.ID, &c.Title, &c.Content); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// nextLabelSerial is 1 + the largest integer n of a label prefix+n in
// project, or 1 when there is none.
func nextLabelSerial(tx *sql.Tx, project, prefix string) (int, error) {
	rows, err := tx.Query(`SELECT label FROM sources WHERE project = ? AND label LIKE ? ESCAPE '\'`, project, strings.TrimSuffix(likeParam(prefix), "%")[1:]+"%")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	next := 1
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			return 0, err
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(label, prefix)); err == nil && n >= next {
			next = n + 1
		}
	}
	return next, rows.Err()
}
