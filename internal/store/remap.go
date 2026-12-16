package store

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

// batchPrefix is the label prefix of ctx_batch outputs, numbered per project
// by IndexSerial.
const batchPrefix = "ctx_batch:"

// Remap moves every row of one old project key to the key config.Resolve now
// gives (upstream surface spec §3.4 steps 3-4). Worktree is set on sources
// that carried the old key, or none, as their worktree.
type Remap struct{ Old, New, Worktree string }

// RemapReport counts what RemapProjects did: keys remapped, source rows
// moved, sources dropped as older duplicates, and (filled by the caller from
// the plan) old keys whose path is gone.
type RemapReport struct{ Keys, Sources, Dropped, Missing int }

// ProjectKeys is every distinct project value in sources, session_meta,
// session_events, tool_stats and stats_totals.
func (s *Store) ProjectKeys() ([]string, error) {
	rows, err := s.db.Query(`SELECT project FROM sources UNION SELECT project FROM session_meta
UNION SELECT project FROM session_events UNION SELECT project FROM tool_stats
UNION SELECT project FROM stats_totals ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RemapProjects rewrites every row of each Remap in one transaction. A moved
// source whose (New, worktree, label) is already stored keeps the newer
// indexed_at (ties: the higher id); the older row goes with its chunks
// (upstream surface plan decision 5). A clashing ctx_batch:<n> label is a
// different output with the same per-project serial: the moved row gets the
// next serial under New and both stay.
func (s *Store) RemapProjects(m []Remap) (RemapReport, error) {
	var rep RemapReport
	tx, err := s.db.Begin()
	if err != nil {
		return rep, err
	}
	defer tx.Rollback()
	for _, r := range m {
		moved, dropped, err := remapSources(tx, r)
		if err != nil {
			return RemapReport{}, err
		}
		rep.Sources += moved
		rep.Dropped += dropped
		for _, table := range []string{"session_meta", "session_events", "tool_stats"} {
			if _, err := tx.Exec("UPDATE "+table+" SET project = ? WHERE project = ?", r.New, r.Old); err != nil {
				return RemapReport{}, err
			}
		}
		if _, err := tx.Exec(`INSERT INTO stats_totals(project, calls, bytes_returned, bytes_kept, first_at)
SELECT ?1, calls, bytes_returned, bytes_kept, first_at FROM stats_totals WHERE project = ?2
ON CONFLICT(project) DO UPDATE SET calls = calls + excluded.calls, bytes_returned = bytes_returned + excluded.bytes_returned,
  bytes_kept = bytes_kept + excluded.bytes_kept, first_at = min(first_at, excluded.first_at)`, r.New, r.Old); err != nil {
			return RemapReport{}, err
		}
		if _, err := tx.Exec("DELETE FROM stats_totals WHERE project = ?", r.Old); err != nil {
			return RemapReport{}, err
		}
		rep.Keys++
	}
	return rep, tx.Commit()
}

// remapSources moves the sources of r.Old one at a time, so an earlier move
// is seen as a duplicate by a later one.
func remapSources(tx *sql.Tx, r Remap) (moved, dropped int, err error) {
	type row struct {
		id              int64
		label, worktree string
		at              string
	}
	rows, err := tx.Query("SELECT id, label, worktree, indexed_at FROM sources WHERE project = ? ORDER BY id", r.Old)
	if err != nil {
		return 0, 0, err
	}
	var old []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.id, &x.label, &x.worktree, &x.at); err != nil {
			rows.Close()
			return 0, 0, err
		}
		old = append(old, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	for _, x := range old {
		wt := x.worktree
		if wt == r.Old || wt == "" {
			wt = r.Worktree
		}
		var otherID int64
		var otherAt string
		err := tx.QueryRow("SELECT id, indexed_at FROM sources WHERE project = ? AND worktree = ? AND label = ? AND id <> ?",
			r.New, wt, x.label, x.id).Scan(&otherID, &otherAt)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return 0, 0, err
		case isBatchSerial(x.label):
			n, err := nextLabelSerial(tx, r.New, batchPrefix)
			if err != nil {
				return 0, 0, err
			}
			x.label = batchPrefix + strconv.Itoa(n)
		case otherAt > x.at || otherAt == x.at && otherID > x.id: // the stored one is newer: drop this one
			if err := deleteSource(tx, x.id); err != nil {
				return 0, 0, err
			}
			dropped++
			continue
		default:
			if err := deleteSource(tx, otherID); err != nil {
				return 0, 0, err
			}
			dropped++
		}
		if _, err := tx.Exec("UPDATE sources SET project = ?, worktree = ?, label = ? WHERE id = ?", r.New, wt, x.label, x.id); err != nil {
			return 0, 0, err
		}
		moved++
	}
	return moved, dropped, nil
}

// isBatchSerial reports whether label is ctx_batch: followed by digits only.
func isBatchSerial(label string) bool {
	n, ok := strings.CutPrefix(label, batchPrefix)
	return ok && n != "" && strings.Trim(n, "0123456789") == ""
}

// deleteSource deletes one source with its chunks in both FTS tables; the
// sources_text_ad trigger drops its raw text.
func deleteSource(tx *sql.Tx, id int64) error {
	for _, q := range []string{"DELETE FROM chunks WHERE source_id = ?", "DELETE FROM chunks_trigram WHERE source_id = ?", "DELETE FROM sources WHERE id = ?"} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return nil
}

// Backup writes a consistent copy of the open DB to path (decision 6). It
// fails when path already exists.
func (s *Store) Backup(path string) error {
	_, err := s.db.Exec("VACUUM INTO ?", path)
	return err
}
