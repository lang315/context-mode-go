# Subagent compaction: Claude Code facts and transcript data

Date: 2026-12-07. Claude Code 2.1.337 (newest in `~/.local/share/claude/versions/`; `claude --version` not run). Read-only. Part A: docs at code.claude.com/docs/en/hooks plus a regex scan of the 2.1.337 binary (JS source text is embedded near offsets 324.7M-374M). Part B: scripts in the session scratchpad (`subcompact/stats.py`), counts only.

## 1. Same PostToolUse payload inside a subagent?

Yes by the docs. Not tested live for a large Bash output in a subagent.

- Doc: "When a subagent calls a tool, tool events such as `PreToolUse` and `PostToolUse` fire the same configured hooks as in the main conversation, and the input carries the `agent_id` and `agent_type` common input fields."
- Doc: "`tool_response`, the result it returned. The exact schema for both depends on the tool." Bash returns "an object with `stdout`, `stderr`, `interrupted`, and `isImage` fields".
- `persistedOutputPath` / `persistedOutputSize` are not in the docs. They are known from the PR 4 spike (`pr4-persisted-spike.md`, main session): extra keys on Bash `tool_response`, `stdout` capped at 30,000 chars.
- Binary: the persist code (around offset 331,990,000, functions `Ie`, `Me`, `NDe`) has no agent or subagent branch. Same code path for every agent. Subagent hooks also carry `agent_id`/`agent_type` (`pr5-spike.md`, live run).

## 2. Can a PostToolUse hook replace what the model sees?

Yes, for built-in tools and MCP tools, in the main session. Docs say the same hooks fire in subagents. Not tested live in a subagent.

- Doc: "`updatedToolOutput` | Replaces the tool's output with the provided value before it is sent to Claude. The value must match the tool's output shape."
- Doc: "`updatedMCPToolOutput` | Replaces the output for MCP tools only. Prefer `updatedToolOutput`, which also works for built-in tools".
- Doc: "Built-in tools return structured objects rather than plain strings. For example, the `Bash` tool returns an object with `stdout`, `stderr`, `interrupted`, and `isImage` fields. For an MCP tool, return a string or an array of content blocks".
- Doc: a replacement that does not match the tool's output shape can make Claude receive the original result.
- Doc limit: "`updatedToolOutput` only changes what Claude sees... Telemetry... captures the original output before the hook runs."
- Doc: `additionalContext` is placed "next to the tool result"; it adds, it does not replace. A top-level `decision: "block"` for PostToolUse only shows the reason; the tool already ran.
- cmgo today: `internal/hookcmd/hookcmd.go:328` prints `{"hookSpecificOutput":{"hookEventName":"PostToolUse","updatedToolOutput":{"stdout":...,"stderr":"","interrupted":...,"isImage":false}}}` for Bash. Spike run 2 (`pr4-persisted-spike.md`) showed the model saw exactly the replacement, also for a persisted output.
- Shapes for Read, Grep and WebFetch `tool_response` are not in the pages read (the docs fetch covered chars 0-200,000 of 299,963). The doc text says the replacement must match each tool's shape. Not found: the exact `tool_response` object for Read and WebFetch. A wrong shape falls back to the original, so each needs its own spike.
- Same mechanism applies in a subagent per the docs: same hooks fire, same field. The cmgo hook would also have to drop its main-session-only check. Hook input carries `agent_id` to tell them apart.

## 3. Does Claude Code already truncate or persist for subagents?

Yes. Same code, same thresholds, no subagent branch (binary scan).

- Persist threshold: `min(tool.maxResultSizeChars, ny)` with `ny=50000` (offset 324,721,219; function `nie` at ~331,99x,xxx). A user setting can override per tool.
- Preview: `OYe=2000` chars. Text: "Output too large (<size>). Full output saved to: <path>" plus the preview. Per-message budget `gze=200000` chars across tool results in one message.
- Per tool (`maxResultSizeChars`):
  - Bash: `bashOutputMaxChars`, default `Tho=30000`, clamped 4,000-128,000 (`NHs`, `Twn`). Env `BASH_MAX_OUTPUT_LENGTH` max `X1a=150000`.
  - Grep: 20,000.
  - WebFetch: `ny` = 50,000.
  - Read: `Infinity` (never persisted). Read has its own limit, 262,144 bytes (`ONt`) and 25,000 tokens (`IHs`); over that it errors.
- A 50 KB Bash output in a subagent: over 30,000 chars, so it is persisted. The model sees about 2 KB (preview) plus the path. The hook sees `stdout` up to 30,000 chars. Inferred from the code and the main-session spike; not run in a subagent.
- Transcript evidence: 119 subagent tool results since 2026-11-06 start with the persisted-output text. Median 2,226 B, max 2,414 B.
- So the biggest Bash result a subagent sees in full is about 30,000 B. In the data the max is 29,652 B.

## 4. Results over 5 KB in subagents (since 2026-11-06)

Method: all `~/.claude/projects/*/*/subagents/*.jsonl` lines with timestamp >= 2026-11-06 (1,415 transcripts with such lines); `tool_result` for a `tool_use` named Bash, Read, Grep or WebFetch; size = UTF-8 bytes of the result text; agent type from the `.meta.json` beside each file. A stub = text contains `tool-results/` or `<persisted-output>`. The earlier probe counted 5,467 / 58.2 MB; the difference is the date filter.

Total: 31,608 raw results, 5,912 over 5 KB, 63.0 MB.

| Tool | All results | Over 5 KB | Bytes | p50 | p90 | max | Stubs |
|---|---|---|---|---|---|---|---|
| Bash | 28,425 | 4,855 | 47.6 MB | 8,177 | 16,668 | 29,652 | 11 |
| Read | 3,072 | 1,043 | 15.0 MB | 10,670 | 28,432 | 60,084 | 0 |
| WebFetch | 111 | 14 | 0.42 MB | 32,556 | 46,376 | 47,024 | 2 |
| Grep | 0 | 0 | 0 | - | - | - | - |

- Grep: the tool is never used in these transcripts. Top tool calls: Bash 28,433, Read 3,072, Write 412, Monitor 403, `ctx_execute` 379, Edit 353. Subagents grep through Bash.
- Persisted stubs are about 2.2 KB, so they sit below 5 KB. The 13 "stubs" above are full results that quote a tool-results path. In effect all large results are full text.
- By agent type (over 5 KB, count / bytes): general-purpose Bash 3,787 / 38.2 MB; general-purpose Read 939 / 13.6 MB; Explore Bash 486 / 4.1 MB; implementer Bash 78 / 0.67 MB; Explore Read 46 / 0.54 MB; claude-code-guide WebFetch 11 / 0.33 MB. The rest is a long tail of named reviewers and one-off agents under 0.33 MB each.

## 5. Re-reads and final messages

Method: for each over-5 KB result, was a later call in the same transcript made with the same key (Bash command, Read `file_path`, Grep pattern+path+glob, WebFetch url)? Exact match only, so it is a lower bound.

- Bash: 1 of 4,855 repeated the same command later.
- Read: 137 of 1,043 (13%) re-read the same file later. A Read of a file the model edited is also counted, so this overstates the need for the unseen rest.
- WebFetch: 0 of 14. Grep: none.
- Final messages (last assistant text of each transcript): 1,409 transcripts; 395 (28%) are over 5 KB. p50 3,258 B, p90 7,327 B, max 20,973 B. Over-5 KB finals by type: general-purpose 310, Explore 72, others 13.

## 6. Estimate: replace every over-5 KB result with a 1 KB summary

Saved = size minus 1,024 B per result; text only, tokens not measured.

| Tool | Results | Bytes saved | Share of its big bytes |
|---|---|---|---|
| Bash | 4,855 | 42.6 MB (full text; 0.11 MB more if stubs counted) | 89% |
| Read | 1,043 | 13.9 MB | 93% |
| Grep | 0 | 0 | - |
| WebFetch | 14 | 0.31 MB (+0.09 stubs) | 75% |

- Bash and Read together: 56.4 MB, about 1.8 MB per day over the 31 days. Relative to transcript context this is an upper bound: it assumes the model never needs the dropped bytes. Read replacement also breaks Edit, which needs the file text in context.
- Bash is the main target: 4,855 results, 3,787 from general-purpose. Bash results never exceed 30,000 B, so a 1 KB summary saves at most 29 KB each.
- Not measured: how often the model would have run a follow-up search after a summary. Bash same-command repeats are rare (1), so the rest of an output is rarely wanted by a re-run; a different command (grep, head) was not tracked.
