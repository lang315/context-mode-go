package store

import "encoding/json"

// SourceOrigin is where a stored source came from: its label and worktree.
type SourceOrigin struct {
	ID              int64
	Label, Worktree string
}

// SourceOrigins lists every source of project.
func (s *Store) SourceOrigins(project string) ([]SourceOrigin, error) {
	rows, err := s.db.Query("SELECT id, label, worktree FROM sources WHERE project = ?", project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceOrigin
	for rows.Next() {
		var o SourceOrigin
		if err := rows.Scan(&o.ID, &o.Label, &o.Worktree); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// notIn is the WHERE tail that leaves the source ids out; "" for none.
func notIn(col string, ids []int64) (string, []any) {
	if len(ids) == 0 {
		return "", nil
	}
	b, _ := json.Marshal(ids) // a []int64 always marshals
	return " AND " + col + " NOT IN (SELECT value FROM json_each(?))", []any{string(b)}
}
