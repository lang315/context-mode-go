package store

import "database/sql"

// PurgeSession deletes one session's session_events and session_meta rows and
// the sources it indexed, with their chunks (U:tools/purge.ts:51-58), and
// returns how many rows went; the count is as in PurgeSource. The DB is shared,
// so only project's rows can go.
func (s *Store) PurgeSession(sessionID, project string) (rows int64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, q := range []string{
		"DELETE FROM session_events WHERE session_id = ? AND project = ?",
		"DELETE FROM session_meta WHERE session_id = ? AND project = ?",
	} {
		n, err := execCount(tx, q, sessionID, project)
		if err != nil {
			return 0, err
		}
		rows += n
	}
	if sessionID == "" { // sources with no known session belong to none
		return rows, tx.Commit()
	}
	chunks, err := deleteSourceChunks(tx, "session_id = ? AND project = ?", sessionID, project)
	if err != nil {
		return 0, err
	}
	sources, err := execCount(tx, "DELETE FROM sources WHERE session_id = ? AND project = ?", sessionID, project)
	if err != nil {
		return 0, err
	}
	return rows + chunks + sources, tx.Commit()
}

// PurgeProject deletes every source of project with its porter and trigram
// chunks, the events and meta rows of the project's sessions, and the
// project's tool_stats rows and stats_totals row (stats spec §4). Returns the sources, sessions (meta
// rows) and tool_stats rows deleted.
// This replaces the TS project scope, which unlinked the per-project DB files
// (purge.ts:277-338); cmgo's DB is shared, so only this project's rows go.
func (s *Store) PurgeProject(project string) (sources, sessions, stats int64, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback()
	if _, err := deleteSourceChunks(tx, "project = ?", project); err != nil {
		return 0, 0, 0, err
	}
	if sources, err = execCount(tx, "DELETE FROM sources WHERE project = ?", project); err != nil {
		return 0, 0, 0, err
	}
	if _, err := tx.Exec("DELETE FROM session_events WHERE project = ? OR session_id IN (SELECT session_id FROM session_meta WHERE project = ?)",
		project, project); err != nil {
		return 0, 0, 0, err
	}
	if sessions, err = execCount(tx, "DELETE FROM session_meta WHERE project = ?", project); err != nil {
		return 0, 0, 0, err
	}
	if _, err := tx.Exec("DELETE FROM call_agents WHERE call_id IN (SELECT call_id FROM tool_calls WHERE project = ?)", project); err != nil {
		return 0, 0, 0, err
	}
	if _, err := tx.Exec("DELETE FROM tool_calls WHERE project = ?", project); err != nil {
		return 0, 0, 0, err
	}
	if stats, err = execCount(tx, "DELETE FROM tool_stats WHERE project = ?", project); err != nil {
		return 0, 0, 0, err
	}
	if _, err := tx.Exec("DELETE FROM stats_totals WHERE project = ?", project); err != nil {
		return 0, 0, 0, err
	}
	return sources, sessions, stats, tx.Commit()
}

// PurgeSource deletes the sources of project with the label given resolves
// to (exact label, then handle; no suffix: a delete names one label), in
// every worktree, with their chunks, in one transaction. A handle that no
// label equals deletes that one source only (U:tools/purge.ts:52-62, spec 7a
// §2). The count is chunks rows plus sources rows (upstream surface plan
// decision 8); no match is 0.
func (s *Store) PurgeSource(project, given string) (int64, error) {
	p, err := s.ResolveSource(Key{Project: project}, "project", given, false)
	if err != nil || p.ID == 0 {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	where, arg := "project = ? AND label = ?", any(p.Label)
	if p.Via == "handle" {
		where, arg = "project = ? AND id = ?", p.ID
	}
	chunks, err := deleteSourceChunks(tx, where, project, arg)
	if err != nil {
		return 0, err
	}
	sources, err := execCount(tx, "DELETE FROM sources WHERE "+where, project, arg)
	if err != nil {
		return 0, err
	}
	return chunks + sources, tx.Commit()
}

// execCount runs a statement and returns its RowsAffected.
func execCount(tx *sql.Tx, query string, args ...any) (int64, error) {
	res, err := tx.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
