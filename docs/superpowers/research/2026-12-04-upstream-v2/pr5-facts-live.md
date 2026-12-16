# PR 5 facts: Claude Code bundle and local data

Date: 2026-12-06. Claude Code 2.1.337 on macOS. Read-only: a scan of the installed Claude Code binary and of local transcripts, plus SQLite checks on a scratch copy of the 2026-12-06 `cmgo.db` backup.

## MCP `_meta` on tools/call

The Claude Code binary (`~/.local/share/claude/versions/2.1.337`) builds the generic MCP tool call with `meta:{"claudecode/toolUseId":<tool use id>, ...}`. Other code paths check that `params._meta["claudecode/toolUseId"]` is a string on `tools/call`. So every `tools/call` that cmgo receives carries the tool use id, the same id the PostToolUse hook gets as `tool_use_id`.

`claudecode/agentId` and `claudecode/agentType` exist, but Claude Code adds them only for a few built-in or remote servers (the `QUa` builder). For any other server it sends nothing, or `agentId` alone when `s6e(server)` is true, which needs a server name and `scope: "dynamic"`. A user stdio server like cmgo gets no agent id. The hook docs (code.claude.com/docs/en/hooks.md) list `agent_id` and `agent_type` in the common hook input when a hook fires inside a subagent.

So the only way for cmgo to attribute a `ctx_*` call to a subagent is the v2 way: the server keys its row by `claudecode/toolUseId`, and the PostToolUse hook, which sees `agent_id`/`agent_type`, attaches the agent by `tool_use_id`. Today cmgo's PostToolUse matcher (`settings.json`) does not include `mcp__cmgo__` tools.

## How much subagents use cmgo (since 2026-11-06)

- `tools/audit/subagent_probe.py --since 2026-11-06`: 1,317 subagent transcripts. 73 of them used a cmgo tool, 638 cmgo calls in total by the probe's count. `general-purpose` made 586 of these calls and `Explore` 23.
- A raw count of `"name":"mcp__cmgo__…"` occurrences in transcripts changed since 2026-11-06: 3,279 in main-session files and 1,406 in `subagents/` files. By that count about 30% of cmgo tool uses come from subagents. The two counts differ in method. Both show that subagent calls are folded into the main session's stats today.
- The same probe found 5,467 raw Bash/Read/Grep/WebFetch results over 5 KB in subagents (58.2 MB). cmgo's Bash compaction applies to the main session only.

## Database size and checks (backup copy, schema v5)

- The file is 122 MB. `chunks_trigram_data` is 64.5 MB and `session_events` is 23.3 MB. Chunk text totals 3.2 MB across 152 sources in 11 projects. No project comes near v2's 500 MB per-project cap.
- `PRAGMA integrity_check`: `ok` in 1.64 s. `PRAGMA quick_check`: `ok` in 0.88 s.
- `hook-errors.log` does not exist on this machine (no hook error logged since the data dir was made, or the file was removed).
