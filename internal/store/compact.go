package store

// Compact runs VACUUM when free pages are at least minFree of the file, then
// truncates the WAL that VACUUM filled (PR 6a spec §4). It reports whether it
// vacuumed. VACUUM fails with "database is locked" while another connection
// holds the write lock; the error is returned. A read transaction does not
// block VACUUM but blocks the TRUNCATE checkpoint: its busy result is ignored
// and the WAL shrinks at a later checkpoint.
func (s *Store) Compact(minFree float64) (bool, error) {
	var free, pages int64
	if err := s.db.QueryRow("PRAGMA freelist_count").Scan(&free); err != nil {
		return false, err
	}
	if err := s.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		return false, err
	}
	if pages == 0 || float64(free) < minFree*float64(pages) {
		return false, nil
	}
	if _, err := s.db.Exec("VACUUM"); err != nil {
		return false, err
	}
	var busy, log, done int
	s.db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &log, &done)
	return true, nil
}
