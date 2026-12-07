# cmgo facts for subagent compaction

Source: branch `upstream-v2-ranking`, read with `git show`. Nothing was run. Spec path: `docs/superpowers/specs/2026-10-27-cmgo-bash-compact-design.md` (called "spec" below).

## 1. Where "main session only" is decided

- Code: `internal/hookcmd/hookcmd.go:262`. `compactBash` returns nil when `tool != "Bash" || input == nil || notNull(h.in, "agent_id") || notNull(h.in, "agent_type")`.
- It is a payload check only. No transcript path is used. `notNull` means the key exists and is not JSON null.
- PreToolUse uses the same test: `hookcmd.go:216`, `subagent := notNull(h.in, "agent_id") || notNull(h.in, "agent_type")`.
- Spec §1 item 2 (spec line 35): "the input has no `agent_id` (main session only)".
- The decision is an owner decision. Spec line 26: "Owner decisions (2026-10-27): threshold 5 KB, skip reading commands; main session only; index inside `cmgo-hook`".
- Spec §7 "Out of scope" (line 127): "Read output (breaks Read-then-Edit, §0), subagents (owner decision; `ctx_search` is deferred there and only 14% of subagents run ToolSearch), PostToolUseFailure."
- So the stated reason is: in a subagent `ctx_search` is a deferred tool and few subagents load it. The model could not follow the pointer.
- The spike showed the hook does work in a subagent (spec line 20): "does the same inside a subagent; the hook input then carries `agent_id` and `agent_type`".
- The 14% figure comes from the subagent-routing spec `2026-10-22-cmgo-subagent-routing-design.md` §1.3: of 1,197 subagents with the block and tools listed, 167 (14%) ran ToolSearch and 39 (3.3%) called a `ctx_*` tool.
- Not found: any spec text that tests compaction in a subagent on real data.

## 2. What the compaction does

- Entry: `postToolUse` at `hookcmd.go:240-252` calls `compactBash` after `recordCallAgent`. Then events are written from the original response.
- Threshold: `internal/compact/compact.go:16-17`, `DefaultMinBytes = 5120`, `MaxBytes = 30000`. `MinBytes` (`compact.go:30-36`) reads `CMGO_BASH_COMPACT_MIN_BYTES`: integer 1-30000 is the threshold, `0` is off, anything else is 5120.
- Size test (`hookcmd.go:~272`): output is stdout + "\n" + stderr (`compact.go:40`). It must be above the threshold and at most 30000 B, unless `persistedOutputPath` is set.
- Other skip conditions (`hookcmd.go:~281`): empty `tool_use_id`; command contains `# cmgo:full` (`compact.go:18`); `routing.ReadsFiles(command)`; `routing.MCPReady(runDir)` false; `isImage`; text not smaller than the output.
- Replacement text, `compact.Text` (`compact.go:93-124`): first 1024 B and last 1024 B cut at lines (`edgeBytes`, `compact.go:20`), then `[cmgo: X.X KB, N lines; the middle is kept out of context. ...]`, up to 20 middle lines matching `error|fail|panic|warn` (each cut to 200 B), then `...`, the tail, a blank line, and the pointer.
- Pointer, `compact.Pointer` (`compact.go:61`): `ctx_search({queries:["<intent>"], source:"<handle>"}) (<n> B); queries:[""] is in order. Verbatim: re-run the command with "# cmgo:full" at the end.` An intent over 256 B becomes `...` (`compact.go:48-55`). Intent is the call `description`, else the command's first line (`hookcmd.go:~305`).
- Handle: `store.SourceHandle(sid)`, `s<base36 id>` (`hookcmd.go:326`).
- Indexing: `st.IndexBashOutput(k, compact.Label(intent, id), output, store.ChunkPlainText(output, 20), ...)` at `hookcmd.go:322`. Label is `bash:<intent up to 80 B>#<tool_use_id>` (`compact.go:68-82`). 20 lines per chunk. Spec §2 says the index variant does not add words to `vocabulary`.
- Stats: one `tool_stats` row per session window, `tool = 'bash-compact'`, `server_id = 'hook'`, `bytes_kept = min(len(output) - len(compact text), 30000)` (spec lines 76-78; code `internal/store/bashcompact.go:16-40`). `kept` is 0 for a persisted output (`hookcmd.go:~318`).
- Retention: spec line 80, "`CleanupIfDue` also deletes `bash:%` sources (and their chunks) older than 48 hours; other sources keep 14 days." Code: `internal/store/store.go:403`.
- Persisted path (PR 4): when `tool_response.persistedOutputPath` is set, the hook reads the file whole (`hookcmd.go:~287`, `readPersisted`). The file must be `<claudeDir>/projects/<slug>/<sid>/tool-results/<file>`, regular, at most 1 MiB (`internal/hookcmd/persisted.go:14-45`). The file holds stdout only; stderr comes from the payload. The pointer gets `PersistedLine(path)`: ` The whole output is also in "<path>"; Read it with offset and limit.` (`compact.go:86-88`). Persisted output is compacted even above 30000 B.
- Output field: `hookSpecificOutput.updatedToolOutput` (`hookcmd.go:~329`):
  `{"hookSpecificOutput":{"hookEventName":"PostToolUse","updatedToolOutput":{"stdout":"<text>","stderr":"","interrupted":<bool>,"isImage":false}}}`
  No `additionalContext`, no `decision`.
- Failure rule (`hookcmd.go:~246`): any failed check or store error prints nothing, so the model sees the original.
- How the model retrieves the rest: the pointer line above, `ctx_search` with `source:"<handle>"`; `queries:[""]` reads in order. `ctx_search` description says it also searches "earlier large Bash output" (`internal/mcpserver/search.go:31`).

## 3. Other tools

- Compaction code exists for Bash only. `compactBash` returns at once for any other tool (`hookcmd.go:262`).
- For Read, Grep, WebFetch the PostToolUse hook only calls `capture.PostToolUse(tool, input, resp, home)` (`hookcmd.go:~250`). That is event capture. `capture/tools.go:50` handles `Read`, `capture/tools.go:68` handles `Grep`. WebFetch: not found in capture.
- Spike result for Read (spec lines 19, 22): `updatedToolOutput` does replace a Read result (`{type, file{...}}`), but "breaks Read-then-Edit: the Edit lands on the real file, but the model re-reads the replacement and believes the file is unchanged." Spec line 24: "compact Bash only, never Read".
- Grep and WebFetch: the spike did not test them. Not found.
- cmgo's own tools (`mcp__cmgo__*`) are excluded: `recordCallAgent` (`internal/hookcmd/callagent.go:12-34`) returns handled for them, with no capture and no compaction.

## 4. Session key

- Session id: `hookio.SessionID` (`internal/hookio/input.go:34-47`). Order: UUID at the end of `transcript_path`, then `session_id`, then `CLAUDE_SESSION_ID`, then `pid-<ppid>`. The hook sets `h.sid` once at `hookcmd.go:121`.
- Whether a subagent payload carries the parent's `session_id` or its own: not proven in the repo. The code assumes it is the parent's. `callagent.go:12-34` records subagent calls under `h.sid` and joins them in `SessionAgents(window)` (`internal/store/agents.go:16-20`) to the session window. That join would be empty if the id differed. The transcript path of a subagent is under `.../<sid>/subagents/agent-*.jsonl` (METHOD.md line 49-51), so its UUID is not at the end of the path. Check a real payload before relying on it.
- Source key: `store.Key{Project: ProjectKey, Worktree: Worktree, Session: h.sid}` (`hookcmd.go:321`). The `sources` row has `project, worktree, session_id` (`internal/store/index.go:152`). No agent_id is stored.
- `readPersisted` requires `parts[1] == sid` (`persisted.go:39`). A subagent's persisted file may sit under the same `<sid>` dir. Not verified.
- `ctx_search` scope `session`: `store/search.go:43-44` uses `session_id = ? AND ? <> ''` with the current session. A subagent source with the parent sid would be included. The default scope is `worktree` (`mcpserver/search.go:82`), and it would be included too.
- Ranking prefers the current session (`store/ranking.go:39`).
- State block: `StateInput(project, session)` reads `sources` where `project = ? AND session_id = ?` (`internal/store/state.go:42`, at most `stateSources`). Subagent `bash:` sources with the same sid would be listed there, if they are kept in a block with a 2,048 B cap. Not checked how `bash:` labels render.
- `ctx_purge` with a session id does not remove `bash:` sources (spec line 80).

## 5. Audit tooling

- `tools/audit/compact_audit.py` (header lines 1-7): "M1 saved = bash-compact kept bytes (DB). M2 recovery = share of compactions followed within 3 tool calls by a ctx_search naming the source or a re-run of the same command (with or without # cmgo:full). M3 net = M1 - bytes those recovering calls returned." `WINDOW = 3` (line 14).
- Spec §5 (lines 98-110): M1 per session; M2 recovery share; M3 net. Judge after 200 compactions. Keep if M2 <= 30% and M3 >= 50% of M1. M2 30-50%: raise the default to 8192 once. Remove if M2 > 50%, M3 < 0, or any compaction loses output. Script verdict lines 159-166 follow this; the case M2 <= 30% and M3 < 50% prints "undecided ... the owner decides".
- M1 reads the DB: `tool_stats WHERE tool = 'bash-compact'` (script line 132). M2 and M3 read transcripts: `glob(ROOT/*/*.jsonl)` (line 139), which are main transcripts only. Subagent transcripts live in `subagents/` below a session dir and are not matched.
- Its `LABEL_RE` (line 13) matches the old pointer text `[cmgo: the full output is indexed as "bash:..."`, not the current handle pointer. Not checked whether it still matches the current format.
- Because compaction never ran in subagents, the DB has no subagent `bash-compact` rows. The audit cannot measure subagents as written. It would need the `subagents/agent-*.jsonl` glob and a way to tell agent rows apart in `tool_stats` (the window is only the session).
- `tools/audit/subagent_probe.py` (lines 1-14) reports per subagent: agent type, routing block, ctx tools listed and used, ToolSearch use, and raw Bash/Read/Grep/WebFetch results over 5 KB (`BIG = 5000`). It finds `subagents` paths (line 98). It does not measure compaction recovery. METHOD.md lines 49-51 define the subagent funnel.
