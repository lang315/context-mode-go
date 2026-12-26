package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Pick is the source a `source` argument names (U:store/fts.ts:706-741).
type Pick struct {
	ID      int64 // 0: not stored; Label is then the given text
	Label   string
	Via     string  // "label" | "handle" | "suffix" | ""
	InScope bool    // found in the asked scope (not only project-wide)
	Other   *Source // Via "label" and the text is also another source's handle
}

// labelSuffixSep separates a label from its "#<call id>" suffix.
const labelSuffixSep = "#"

// ResolveSource names the source given stands for: in the asked scope the
// exact label (newest row), then a handle of a row in scope, then, with
// suffix, the newest label "<given>#<rest>" with no other "#"; then the same
// over the whole project with InScope false. No match gives ID 0.
func (s *Store) ResolveSource(k Key, scope, given string, suffix bool) (Pick, error) {
	if scope != "project" {
		p, err := s.pickIn(k, scope, given, suffix)
		if err != nil || p.ID != 0 {
			p.InScope = true
			return p, err
		}
	}
	p, err := s.pickIn(k, "project", given, suffix)
	p.InScope = scope == "project" && p.ID != 0
	return p, err
}

func (s *Store) pickIn(k Key, scope, given string, suffix bool) (Pick, error) {
	where, sargs := scopeWhere("", scope, k)
	handleID, isHandle := ParseSourceHandle(given)
	var id int64
	err := s.db.QueryRow("SELECT id FROM sources WHERE project = ? AND label = ?"+where+" ORDER BY id DESC LIMIT 1",
		append([]any{k.Project, given}, sargs...)...).Scan(&id)
	if err == nil {
		p := Pick{ID: id, Label: given, Via: "label"}
		if isHandle && handleID != id { // the collision note names the handle's source anywhere in the project
			var other Source
			err := s.db.QueryRow("SELECT id, label FROM sources WHERE project = ? AND id = ?", k.Project, handleID).Scan(&other.ID, &other.Label)
			if err == nil && other.Label != given {
				p.Other = &other
			} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return Pick{}, err
			}
		}
		return p, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Pick{}, err
	}
	if isHandle {
		var label string
		err := s.db.QueryRow("SELECT label FROM sources WHERE project = ? AND id = ?"+where, append([]any{k.Project, handleID}, sargs...)...).Scan(&label)
		if err == nil {
			return Pick{ID: handleID, Label: label, Via: "handle"}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Pick{}, err
		}
	}
	if suffix {
		prefix := given + labelSuffixSep
		rows, err := s.db.Query("SELECT id, label FROM sources WHERE project = ? AND substr(label, 1, ?) = ?"+where+" ORDER BY id DESC",
			append([]any{k.Project, len([]rune(prefix)), prefix}, sargs...)...)
		if err != nil {
			return Pick{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var p Pick
			if err := rows.Scan(&p.ID, &p.Label); err != nil {
				return Pick{}, err
			}
			if strings.LastIndex(p.Label, labelSuffixSep) == len(given) {
				p.Via = "suffix"
				return p, nil
			}
		}
		if err := rows.Err(); err != nil {
			return Pick{}, err
		}
	}
	return Pick{Label: given}, nil
}

// CountSources counts the rows in scope with label ("" = all labels), without
// the exclude ids.
func (s *Store) CountSources(k Key, scope, label string, exclude ...int64) (int, error) {
	where, args := scopeWhere("", scope, k)
	not, nargs := notIn("id", exclude)
	where, args = where+not, append(args, nargs...)
	q := "SELECT count(*) FROM sources WHERE project = ?" + where
	args = append([]any{k.Project}, args...)
	if label != "" {
		q += " AND label = ?"
		args = append(args, label)
	}
	var n int
	err := s.db.QueryRow(q, args...).Scan(&n)
	return n, err
}

// StoredSources is the newest row of each label in scope, newest first, up to
// limit, without the exclude ids.
func (s *Store) StoredSources(k Key, scope string, limit int, exclude ...int64) ([]Source, error) {
	where, args := scopeWhere("", scope, k)
	not, nargs := notIn("id", exclude)
	where, args = where+not, append(args, nargs...)
	rows, err := s.db.Query(`SELECT id, label, chunk_count, code_chunk_count, indexed_at, first_chunk FROM sources
WHERE id IN (SELECT max(id) FROM sources WHERE project = ?`+where+` GROUP BY label) ORDER BY id DESC LIMIT ?`,
		append(append([]any{k.Project}, args...), limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var src Source
		var at string
		if err := rows.Scan(&src.ID, &src.Label, &src.ChunkCount, &src.CodeChunkCount, &at, &src.FirstChunk); err != nil {
			return nil, err
		}
		src.IndexedAt, _ = time.Parse(sqliteTime, at)
		out = append(out, src)
	}
	return out, rows.Err()
}

// Card is what the source card shows (upstream surface plan decision 1).
type Card struct {
	Label  string
	Bytes  int64 // source_text.body when stored, else the chunk contents
	Chunks int
	Kind   string // "url" for an http(s) label, else "content"
}

// SourceCard reads the card of source id.
func (s *Store) SourceCard(id int64) (Card, error) {
	var c Card
	var first sql.NullInt64
	var body sql.NullInt64
	err := s.db.QueryRow(`SELECT label, chunk_count, first_chunk, (SELECT length(CAST(body AS BLOB)) FROM source_text WHERE source_id = ?1)
FROM sources WHERE id = ?1`, id).Scan(&c.Label, &c.Chunks, &first, &body)
	c.Kind = "content"
	if strings.HasPrefix(c.Label, "http://") || strings.HasPrefix(c.Label, "https://") {
		c.Kind = "url"
	}
	if err != nil {
		return c, err
	}
	if body.Valid {
		c.Bytes = body.Int64
		return c, nil
	}
	where, args := chunkFilter(first, c.Chunks, id)
	err = s.db.QueryRow("SELECT COALESCE(SUM(length(CAST(content AS BLOB))), 0) FROM chunks WHERE "+where, args...).Scan(&c.Bytes)
	return c, err
}

// SourceText is the stored text of source id: source_text.body when that row
// exists, else the chunk contents joined in rowid order (spec §8).
func (s *Store) SourceText(id int64) (string, error) {
	var body string
	err := s.db.QueryRow("SELECT body FROM source_text WHERE source_id = ?", id).Scan(&body)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return body, err
	}
	where, args, err := s.sourceChunkWhere(id)
	if err != nil {
		return "", err
	}
	rows, err := s.db.Query("SELECT content FROM chunks WHERE "+where+" ORDER BY rowid", args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return "", err
		}
		b.WriteString(c)
	}
	return b.String(), rows.Err()
}
