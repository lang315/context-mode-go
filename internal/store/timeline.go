package store

import (
	"cmp"
	"slices"
	"time"
)

// TimelineRow is one line of a timeline page (upstream surface plan Task 3).
type TimelineRow struct {
	TS       time.Time
	Label    string // event category, source label, or "memory <label>"
	SourceID int64  // sources only, else 0
	Seq      int64  // event id; 0 = no "#<seq>"
	Text     string // event data, the source's first chunk, or the memory file text
	Kind     int    // 0 event, 1 source, 2 memory: the tie order
}

// timelineFetch is how many rows past the page each table may return so a
// page can run to the end of its last timestamp group.
// shortcut: a group larger than this is cut and `more` still reports it; raise it if timeline pages show that.
const timelineFetch = 500

// msOf is the SQL for a UTC 'YYYY-MM-DD HH:MM:SS' column as Unix milliseconds.
func msOf(col string) string {
	return "CAST(round((julianday(" + col + ") - 2440587.5) * 86400000) AS INTEGER)"
}

// Timeline is the oldest-first page after afterMs (0 = from the start):
// events (the current session's for scope session, else the project's),
// sources in scope (text: first chunk), and mem. source "session-events"
// keeps events only; another source keeps that exact label's sources only,
// and a non-zero sourceID (a handle, spec 7a §2) that one source of them.
// The page is limit rows run to the end of the last timestamp group; more
// reports rows past it. The exclude source ids are left out.
func (s *Store) Timeline(k Key, scope, source string, sourceID, afterMs int64, limit int, mem []TimelineRow, exclude ...int64) ([]TimelineRow, bool, error) {
	fetch := limit + timelineFetch
	var rows []TimelineRow
	cut := false
	if source == "" || source == "session-events" {
		q := "SELECT " + msOf("created_at") + ", category, id, data FROM session_events WHERE project = ? AND " + msOf("created_at") + " > ?"
		args := []any{k.Project, afterMs}
		if scope == "session" {
			q += " AND session_id = ? AND ? <> ''"
			args = append(args, k.Session, k.Session)
		}
		got, err := s.timelineRows(q+" ORDER BY created_at, id LIMIT ?", append(args, fetch), 0)
		if err != nil {
			return nil, false, err
		}
		cut = cut || len(got) == fetch
		rows = append(rows, got...)
	}
	if source != "session-events" {
		where, sargs := scopeWhere("", scope, k)
		q := "SELECT " + msOf("indexed_at") + ", label, id, COALESCE(CASE WHEN first_chunk IS NOT NULL THEN (SELECT content FROM chunks WHERE rowid = sources.first_chunk AND source_id = sources.id) WHEN chunk_count > 0 THEN (SELECT content FROM chunks WHERE source_id = sources.id ORDER BY rowid LIMIT 1) END, '') FROM sources WHERE project = ?" + where + " AND " + msOf("indexed_at") + " > ?"
		args := append(append([]any{k.Project}, sargs...), afterMs)
		if source != "" {
			q += " AND label = ?"
			args = append(args, source)
		}
		if sourceID != 0 {
			q += " AND id = ?"
			args = append(args, sourceID)
		}
		not, nargs := notIn("id", exclude)
		q, args = q+not, append(args, nargs...)
		got, err := s.timelineRows(q+" ORDER BY indexed_at, id LIMIT ?", append(args, fetch), 1)
		if err != nil {
			return nil, false, err
		}
		cut = cut || len(got) == fetch
		rows = append(rows, got...)
	}
	if source == "" {
		for _, m := range mem {
			if m.TS.UnixMilli() > afterMs {
				rows = append(rows, m)
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b TimelineRow) int {
		return cmp.Or(a.TS.Compare(b.TS), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Seq, b.Seq), cmp.Compare(a.SourceID, b.SourceID), cmp.Compare(a.Label, b.Label))
	})
	n := min(limit, len(rows))
	for n > 0 && n < len(rows) && rows[n].TS.Equal(rows[n-1].TS) {
		n++
	}
	return rows[:n], n < len(rows) || cut, nil
}

// timelineRows scans (ms, label, id, text) rows of one kind: an event's id
// is its Seq, a source's its SourceID.
func (s *Store) timelineRows(q string, args []any, kind int) ([]TimelineRow, error) {
	rs, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []TimelineRow
	for rs.Next() {
		var ms, id int64
		r := TimelineRow{Kind: kind}
		if err := rs.Scan(&ms, &r.Label, &id, &r.Text); err != nil {
			return nil, err
		}
		r.TS = time.UnixMilli(ms).UTC()
		if kind == 0 {
			r.Seq = id
		} else {
			r.SourceID = id
		}
		out = append(out, r)
	}
	return out, rs.Err()
}
