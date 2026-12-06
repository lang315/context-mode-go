package store

import "time"

// checkpointRetry is the wait before the one retry of a busy checkpoint.
const checkpointRetry = 500 * time.Millisecond

// Compact runs VACUUM when free pages are at least minFree of the file, then
// truncates the WAL that VACUUM filled (PR 6a spec §4). It reports whether it
// vacuumed and whether the TRUNCATE checkpoint finished. VACUUM fails with
// "database is locked" while another connection holds the write lock; the
// error is returned. A read transaction does not block VACUUM but blocks the
// checkpoint: it is retried once after checkpointRetry, and when it is still
// busy the WAL shrinks at a later checkpoint.
func (s *Store) Compact(minFree float64) (vacuumed, truncated bool, err error) {
	var free, pages int64
	if err := s.db.QueryRow("PRAGMA freelist_count").Scan(&free); err != nil {
		return false, false, err
	}
	if err := s.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		return false, false, err
	}
	if pages == 0 || float64(free) < minFree*float64(pages) {
		return false, false, nil
	}
	if _, err := s.db.Exec("VACUUM"); err != nil {
		return false, false, err
	}
	if truncated = s.truncateWAL(); !truncated {
		time.Sleep(checkpointRetry)
		truncated = s.truncateWAL()
	}
	return true, truncated, nil
}

// truncateWAL runs wal_checkpoint(TRUNCATE) and reports whether it finished
// (busy column 0).
func (s *Store) truncateWAL() bool {
	var busy, log, done int
	err := s.db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &done)
	return err == nil && busy == 0
}
