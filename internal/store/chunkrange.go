package store

import (
	"database/sql"
	"errors"
	"strconv"
)

// chunkFilter is the WHERE fragment (without WHERE) selecting one source's
// chunks in either FTS table: its rowid range when first_chunk is known, else
// every row with its source_id (a scan). The source_id test stays with the
// range so a wrong range never reaches another source's rows (PR 6a spec §2.3).
func chunkFilter(first sql.NullInt64, count int, sourceID int64) (string, []any) {
	if first.Valid && count > 0 {
		return "rowid BETWEEN ? AND ? AND source_id = ?", []any{first.Int64, first.Int64 + int64(count) - 1, sourceID}
	}
	return "source_id = ?", []any{sourceID}
}

// deleteSourceChunks deletes, from both FTS tables, the chunks of every
// sources row matching where (a predicate over sources columns, with args
// bound in order). It returns the number of chunks rows deleted and leaves
// the sources rows to the caller. A source with no chunks costs nothing.
func deleteSourceChunks(tx *sql.Tx, where string, args ...any) (int64, error) {
	type src struct {
		id    int64
		first sql.NullInt64
		count int
	}
	rows, err := tx.Query("SELECT id, first_chunk, chunk_count FROM sources WHERE "+where, args...)
	if err != nil {
		return 0, err
	}
	var srcs []src
	for rows.Next() {
		var x src
		if err := rows.Scan(&x.id, &x.first, &x.count); err != nil {
			rows.Close()
			return 0, err
		}
		srcs = append(srcs, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var total int64
	for _, x := range srcs {
		if x.count == 0 && !x.first.Valid {
			continue
		}
		f, a := chunkFilter(x.first, x.count, x.id)
		n, err := execCount(tx, "DELETE FROM chunks WHERE "+f, a...)
		if err != nil {
			return 0, err
		}
		total += n
		if _, err := tx.Exec("DELETE FROM chunks_trigram WHERE "+f, a...); err != nil {
			return 0, err
		}
	}
	return total, nil
}

// sourceChunkWhere is chunkFilter for source id, read from its sources row.
// A missing row gets the scan, as every reader had before first_chunk.
func (s *Store) sourceChunkWhere(id int64) (string, []any, error) {
	var first sql.NullInt64
	var count int
	err := s.db.QueryRow("SELECT first_chunk, chunk_count FROM sources WHERE id = ?", id).Scan(&first, &count)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", nil, err
	}
	w, a := chunkFilter(first, count, id)
	return w, a, nil
}

// BackfillFirstChunk sets first_chunk on sources an older binary wrote, with
// the migration's rule: only a contiguous range whose size is chunk_count. It
// returns the rows set. A source that cannot be filled stays NULL, so each call
// looks only at sources with an id above meta.first_chunk_backfill_id, the
// highest id already examined; a later source from an older serve has a higher
// id. With nothing new to examine it only reads (PR 6a spec §2.5).
func (s *Store) BackfillFirstChunk() (int64, error) {
	var done, top int64
	var v string
	switch err := s.db.QueryRow("SELECT value FROM meta WHERE key = 'first_chunk_backfill_id'").Scan(&v); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return 0, err
	default:
		done, _ = strconv.ParseInt(v, 10, 64)
	}
	var missing int
	err := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM sources WHERE id > ? AND first_chunk IS NULL AND chunk_count > 0), COALESCE((SELECT max(id) FROM sources), 0)", done).Scan(&missing, &top)
	if err != nil || missing == 0 {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE sources SET first_chunk = r.a
FROM (SELECT source_id, min(rowid) AS a, max(rowid) AS b, count(*) AS n FROM chunks WHERE source_id > ?1 GROUP BY source_id) AS r
WHERE sources.id > ?1 AND sources.first_chunk IS NULL AND r.source_id = sources.id AND r.b - r.a + 1 = r.n AND r.n = sources.chunk_count`, done)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec("INSERT INTO meta (key, value) VALUES ('first_chunk_backfill_id', ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", strconv.FormatInt(top, 10)); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
