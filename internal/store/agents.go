package store

// AgentStat is one subagent type's calls in a session window (PR 5 spec §2.5).
type AgentStat struct {
	Type                  string
	Calls, Kept, Returned int64
}

// AddCallAgent records the subagent type the PostToolUse hook saw for a
// ctx_* call (PR 5 spec §2.4). A repeated id keeps the first row.
func (s *Store) AddCallAgent(callID, agentType string) error {
	_, err := s.db.Exec("INSERT OR IGNORE INTO call_agents (call_id, agent_type) VALUES (?, ?)", callID, agentType)
	return err
}

// SessionAgents sums window's calls that have an agent row, per subagent
// type, by calls descending, then type.
func (s *Store) SessionAgents(window string) ([]AgentStat, error) {
	rows, err := s.db.Query(`SELECT a.agent_type, count(*), sum(c.kept), sum(c.returned) FROM tool_calls c JOIN call_agents a USING (call_id)
WHERE c.window = ? GROUP BY a.agent_type ORDER BY count(*) DESC, a.agent_type`, window)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentStat
	for rows.Next() {
		var a AgentStat
		if err := rows.Scan(&a.Type, &a.Calls, &a.Kept, &a.Returned); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
