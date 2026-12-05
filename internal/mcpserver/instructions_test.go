package mcpserver

import (
	"strings"
	"testing"
)

func TestServerInstructions(t *testing.T) {
	h := newHarness(t, nil)
	if got := h.Session.InitializeResult().Instructions; got != serverInstructions || !strings.HasPrefix(got, "cmgo keeps large output") {
		t.Fatalf("instructions = %q", got)
	}
}
