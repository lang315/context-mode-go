package doctor

import (
	"fmt"
	"path/filepath"

	"github.com/lang315/context-mode-go/internal/store"
)

// checkIntegrity runs PRAGMA integrity_check on a read-only open (PR 5 spec
// §3.2). It returns "" to skip the line when the file does not open: the
// Database line already reports that.
func checkIntegrity(dbPath string) string {
	st, err := store.OpenReadOnly(dbPath)
	if err != nil {
		return ""
	}
	defer st.Close()
	r, err := st.IntegrityCheck()
	if err != nil {
		r = err.Error() // a check that cannot run is a damaged file too
	}
	if r == "ok" {
		return "[OK] Integrity: ok"
	}
	dir := filepath.Dir(dbPath)
	return "[FAIL] Integrity: " + r + " — fix: quit every Claude Code session, then move cmgo.db, cmgo.db-wal and cmgo.db-shm in " + dir +
		" aside (or restore a copy from " + filepath.Join(dir, "backups") + "); cmgo creates a new empty database on next start"
}

// checkIndex counts this project's sources and chunks and every project's
// sources (PR 5 spec §3.3); "" skips the line when the file does not open.
func checkIndex(dbPath, project string) string {
	st, err := store.OpenReadOnly(dbPath)
	if err != nil {
		return ""
	}
	defer st.Close()
	n, m, all, err := st.IndexCounts(project)
	if err != nil {
		return "[FAIL] Index: " + err.Error()
	}
	return fmt.Sprintf("[OK] Index: this project %d sources, %d chunks; all projects %d sources", n, m, all)
}

// newerSchema returns the Database line for a file whose user_version is
// above this binary's (PR 5 spec §3.1), else "". A missing or unreadable
// file is left to checkDatabase.
func newerSchema(dbPath string) string {
	st, err := store.OpenReadOnly(dbPath)
	if err != nil {
		return ""
	}
	defer st.Close()
	v, err := st.UserVersion()
	if err != nil || v <= store.LatestSchema() {
		return ""
	}
	return fmt.Sprintf("[WARN] Database: %s schema v%d is newer than this cmgo (v%d) — fix: install the newer cmgo again, or restore the backup taken before it",
		dbPath, v, store.LatestSchema())
}
