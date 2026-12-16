# PR 5 spike: subagent id join for ctx_* stats

Date: 2026-12-06. Claude Code 2.1.337 on macOS. One `claude -p` run with the owner's OK (Q98), in a scratch project, with `--setting-sources project`, a scratch `--settings` file, `--mcp-config` + `--strict-mcp-config`, so neither the live cmgo hooks nor the cmgo MCP server ran. The setup:

- A scratch stdio MCP server `spike` with one tool, `echo`, that logged `params._meta` of each `tools/call`. With `fail: true` the tool returned `isError: true`.
- Scratch PostToolUse and PostToolUseFailure hooks on the matcher `mcp__spike__.*`. Each logged `hook_event_name`, `tool_name`, `tool_use_id`, `agent_id`, `agent_type` and `session_id`.

The prompt had the main session call `echo` once. Then a `general-purpose` subagent called it twice, once normally and once with `fail: true`.

## Log (session id and agent id shortened)

```
tools/call  _meta {"claudecode/toolUseId":"toolu_01SvoGMP…","progressToken":2}  args {"text":"main"}
PostToolUse         tool_use_id toolu_01SvoGMP…  agent_id (absent)  agent_type (absent)
tools/call  _meta {"claudecode/toolUseId":"toolu_013SwnKu…","progressToken":3}  args {"text":"sub-ok"}
PostToolUse         tool_use_id toolu_013SwnKu…  agent_id aff4216a…  agent_type general-purpose
tools/call  _meta {"claudecode/toolUseId":"toolu_01Bzz7Wq…","progressToken":4}  args {"text":"sub-fail","fail":true}
PostToolUseFailure  tool_use_id toolu_01Bzz7Wq…  agent_id aff4216a…  agent_type general-purpose
```

## Facts

1. `_meta["claudecode/toolUseId"]` and the hook's `tool_use_id` are byte-equal for all three calls, in the main session and in the subagent.
2. Inside the subagent the hook input has `agent_id` and `agent_type` (`general-purpose`). In the main session both are absent. The hook's `session_id` is the main session's in both cases.
3. The matcher `mcp__spike__.*` matches the server's tool on both events.
4. A tool result with `isError: true` fires PostToolUseFailure, not PostToolUse. A normal result fires PostToolUse.
