package hookcmd

import (
	"strings"

	"github.com/lang315/context-mode-go/internal/routing"
)

// recordCallAgent handles PostToolUse and PostToolUseFailure for cmgo's own
// tools (PR 5 spec §2.4): handled is true for any tool with
// routing.ToolPrefix, which gets no capture event and no compaction. Inside a
// subagent (agent_id a non-empty string) with a tool_use_id, it stores the
// call's agent type, agent_type or "subagent", for ctx_stats to join with
// the server's row. Otherwise it opens no store.
func recordCallAgent(h *hookCtx, tool string) (handled bool, err error) {
	if !strings.HasPrefix(tool, routing.ToolPrefix) {
		return false, nil
	}
	agentID, _ := h.in.String("agent_id")
	callID, _ := h.in.String("tool_use_id")
	if agentID == "" || callID == "" {
		return true, nil
	}
	agentType, _ := h.in.String("agent_type")
	if agentType == "" {
		agentType = "subagent"
	}
	st, err := h.openStore()
	if err != nil {
		return true, err
	}
	defer st.Close()
	return true, st.AddCallAgent(callID, agentType)
}
