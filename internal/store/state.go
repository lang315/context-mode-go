package store

import (
	"database/sql"
	"errors"

	"github.com/lang315/context-mode-go/internal/state"
)

// stateSources is the per-section cap of the state block: more sources can
// never be shown (PR 4 plan decision 4).
const stateSources = 85

// StateInput reads what the state block is rendered from for one project
// and session (PR 4 spec §2). Upto is the session's max event id of any
// type; Events are the block's types in id order; Sources are the session's
// newest 85 sources, in id order.
func (s *Store) StateInput(project, session string) (state.Input, error) {
	in := state.Input{Session: session}
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM session_events WHERE project = ? AND session_id = ?`,
		project, session).Scan(&in.Upto); err != nil {
		return in, err
	}
	rows, err := s.db.Query(`SELECT id, type, data FROM session_events
WHERE project = ? AND session_id = ? AND type IN ('user_prompt', 'error_tool', 'file_edit', 'file_write', 'decision_question')
ORDER BY id`, project, session)
	if err != nil {
		return in, err
	}
	defer rows.Close()
	for rows.Next() {
		var e state.Event
		if err := rows.Scan(&e.ID, &e.Type, &e.Data); err != nil {
			return in, err
		}
		in.Events = append(in.Events, e)
	}
	if err := rows.Err(); err != nil {
		return in, err
	}
	src, err := s.db.Query(`SELECT id, label FROM (SELECT id, label FROM sources
WHERE project = ? AND session_id = ? AND agent_type = '' ORDER BY id DESC LIMIT ?) ORDER BY id`, project, session, stateSources)
	if err != nil {
		return in, err
	}
	defer src.Close()
	for src.Next() {
		var r state.Source
		if err := src.Scan(&r.ID, &r.Label); err != nil {
			return in, err
		}
		in.Sources = append(in.Sources, r)
	}
	return in, src.Err()
}

// EventData returns the data of event id when it belongs to project and
// session; ok is false otherwise.
func (s *Store) EventData(project, session string, id int64) (data string, ok bool, err error) {
	err = s.db.QueryRow(`SELECT data FROM session_events WHERE id = ? AND project = ? AND session_id = ?`,
		id, project, session).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return data, err == nil, err
}
