package mcpserver

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTextResultSanitizesUTF8(t *testing.T) {
	r := TextResult("ok \xff end", true)
	tc := r.Content[0].(*mcp.TextContent)
	if tc.Text != "ok � end" || !r.IsError {
		t.Fatalf("%q %v", tc.Text, r.IsError)
	}
}
