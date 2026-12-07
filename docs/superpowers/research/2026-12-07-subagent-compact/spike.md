# Spike: compacting Bash output inside a subagent

Date: 2026-12-07. Claude Code 2.1.337 on macOS. One `claude -p` run with the owner's OK (Q152):
- in a scratch project, with `--setting-sources project`, a scratch `--settings` file, and `--mcp-config` (empty) with `--strict-mcp-config`, so neither the live cmgo hooks nor its MCP server ran;
- `--allowedTools "Agent,Bash"`, so a `Read` call succeeds only if Claude Code allows it without a rule;
- model `sonnet`.

Setup: a scratch PostToolUse hook on matcher `Bash`. It logged the payload shape. When `agent_id` was set and the output contained a marker, it:
1. wrote the full stdout to `<projects>/<slug>/<session_id>/tool-results/cmgo-<tool_use_id>.txt`;
2. returned `hookSpecificOutput.updatedToolOutput` with `stdout` replaced by a short notice naming that file.

The main session asked one `general-purpose` subagent to:
1. print about 19 KB (2,000 lines ending in a marker), then Read the named file at offset 1998;
2. print 40,000 characters on one line, then Read the file Claude Code persisted.

## Hook log (shortened)

```
agent_id yes  agent_type general-purpose  session_id <parent>  transcript_path projects/<slug>/<parent>.jsonl
  tool_response keys: interrupted isImage noOutputExpected stderr stdout          stdout 18,914
  wrote ~/.claude/projects/<slug>/<parent>/tool-results/cmgo-toolu_016K….txt
agent_id yes  agent_type general-purpose  session_id <parent>  transcript_path projects/<slug>/<parent>.jsonl
  tool_response keys: … persistedOutputPath persistedOutputSize stderr stdout    stdout 30,000
  persistedOutputPath ~/.claude/projects/<slug>/<parent>/tool-results/bg72epakm.txt
```

## Subagent report (verbatim summary)

| Step | What happened |
|---|---|
| 1 | Output replaced by the hook's notice, which named the file. |
| 2 | Read with offset 1998 succeeded; last line `MARKER-XYZ-123`. |
| 3 | Claude Code's own notice: `Output too large (39.1KB)`, a 2 KB preview and the saved path. |
| 4 | Read was not denied, but it failed: `File content (40008 tokens) exceeds maximum allowed tokens (25000)`. The file is one long line, so `limit 1` still covers all of it. |

## Facts

1. Inside a subagent, the hook's `session_id` and `transcript_path` are the **parent** session's. So `<projects>/<slug>/<session_id>/tool-results/` is the same directory Claude Code uses for that session's persisted outputs, including those of its subagents.
2. `persistedOutputPath` and `persistedOutputSize` are in a subagent's Bash `tool_response` when output passes 30,000 characters. The hook's `stdout` holds the first 30,000 characters.
3. `updatedToolOutput` with the Bash shape (`stdout`, `stderr`, `interrupted`, `isImage`) replaces what the subagent model sees.
4. A subagent can Read a file the hook wrote into that `tool-results` directory without an allow rule and without a prompt, even with Read not in `--allowedTools`. Claude Code treats the directory as readable.
5. Read has a 25,000-token limit per call. A file that is one very long line (minified JSON, base64) cannot be read in pieces by line offset. For such output the `ctx_search` pointer is the only way to the rest.

Left behind: the scratch project's transcript directory under `~/.claude/projects/-private-tmp-…-subspike-proj/`, as earlier spikes did.
