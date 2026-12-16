package store

import (
	"errors"
	"strings"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// SchemaVersion returns PRAGMA user_version: how many migrations the file has.
func (s *Store) SchemaVersion() (int, error) {
	var v int
	err := s.db.QueryRow("PRAGMA user_version").Scan(&v)
	return v, err
}

// ProbeFTS5 is the TS doctor FTS5 test (S:4213-4229) on an in-memory DB:
// create an fts5 table, insert a row and find it with MATCH.
func ProbeFTS5() error {
	db, err := driver.Open(":memory:", fts5.Register)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("CREATE VIRTUAL TABLE fts_test USING fts5(content)"); err != nil {
		return err
	}
	if _, err := db.Exec("INSERT INTO fts_test(content) VALUES ('hello world')"); err != nil {
		return err
	}
	var got string
	if err := db.QueryRow("SELECT content FROM fts_test WHERE fts_test MATCH 'hello'").Scan(&got); err != nil {
		return err
	}
	if got != "hello world" {
		return errors.New("unexpected result")
	}
	return nil
}

// IntegrityCheck returns the first row of PRAGMA integrity_check: "ok" for a
// sound file (PR 5 spec §3.2). The "*** in database main ***" header row
// says nothing, so the row after it is returned, or the error that ends the
// rows there (on a damaged page: "database disk image is malformed").
func (s *Store) IntegrityCheck() (string, error) {
	rows, err := s.db.Query("PRAGMA integrity_check")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			return "", err
		}
		if !strings.HasPrefix(r, "*** in database ") {
			return r, nil
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return "", errors.New("integrity_check returned no rows")
}

// IndexCounts counts project's sources and chunks, and every project's
// sources (PR 5 spec §3.3).
func (s *Store) IndexCounts(project string) (sources, chunks, allSources int, err error) {
	err = s.db.QueryRow(`SELECT (SELECT count(*) FROM sources WHERE project = ?1),
  (SELECT count(*) FROM chunks WHERE source_id IN (SELECT id FROM sources WHERE project = ?1)),
  (SELECT count(*) FROM sources)`, project).Scan(&sources, &chunks, &allSources)
	return
}
