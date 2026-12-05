# PR 3 spike: does Claude Code give an MCP server its roots?

Date: 2026-12-05. Claude Code 2.1.337, go-sdk v1.8.0. Run with the owner's OK.

Setup: a scratch MCP server (`probe`, source below) with one tool, `roots`. Two `claude -p` runs from `proj/` (one per probe version), each with `--mcp-config` (probe only), `--strict-mcp-config`, `--add-dir adddir` and `--settings` holding `permissions.additionalDirectories: [settingsdir]`. All dirs were in the session scratchpad.

## Result

1. **A plain `roots/list` from a tool handler fails at once.** The negotiated protocol is `2026-07-28`, and go-sdk refuses to send it:
   `"roots/list" cannot be sent while serving a request on protocol version 2026-07-28: return an InputRequests map instead (multi round-trip requests, SEP-2322)`
2. **The multi round-trip form works.** The tool returned `InputRequests{"roots": ListRootsParams{}}` with `RequestState: "r1"`. Claude Code called the tool again 2 ms later with `inputResponses.roots` and `requestState: "r1"`. The model saw only the second reply.
3. **The roots list holds the launch dir, `--add-dir` and `additionalDirectories`**, in that order, as `file://` URIs (scratchpad prefix shortened to `…`):
   `{"roots":[{"uri":"file:///…/roots-spike/proj"},{"uri":"file:///…/roots-spike/adddir"},{"uri":"file:///…/roots-spike/settingsdir"}]}`
4. Client capabilities, in `InitializeParams` and in each request's `_meta`: `roots: {listChanged: true}`, `elicitation: {form, url}`, extension `io.modelcontextprotocol/tasks`. The SDK's `InitializedHandler` did not fire on this protocol. No `notifications/roots/list_changed` was seen. The roots did not change during the run, so this says nothing about it.
5. Not tested: the interactive `/add-dir` command (only the `--add-dir` flag and settings).
6. Side effects: each run wrote a session transcript under `~/.claude/projects`, and the live cmgo hooks recorded its events in the real `cmgo.db`.

## Probe tool handler (second version)

```go
func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if len(req.Params.InputResponses) == 0 {
		return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"roots": &mcp.ListRootsParams{}}, RequestState: "r1"}, nil
	}
	b, _ := json.Marshal(req.Params.InputResponses["roots"])
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
}
```
