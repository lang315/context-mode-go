# PR 5 facts from upstream context-mode v2.2.7 (Claude Code only)

Source tree: the read-only clone at `/private/tmp/claude-501/-Users-lang-GolandProjects-github-com-lang315-context-mode-go/cff559b8-5989-4128-92c0-af594c0b533c/scratchpad/upstream-v2`.
Citation form: `U:<path relative to that clone>:<line>`. Facts only. Nothing was run from the clone.

## 1. C10 subagent stats

### 1.1 Schema

- Schema version is 9. `U:src/core/contracts/constants.ts:171` (`SCHEMA_VERSION = 9`; comment: "8 = events.subagent (D-1437-STATS-ROW-1); 9 = events.call_id (D-1440-CC-SUBAGENT-1)").
- DDL_V8 is exactly `ALTER TABLE events ADD COLUMN subagent TEXT;`. Comment: "the subagent type of a host call, so ctx_stats shows it under its host. NULL = a main-session call (every existing row); a plain ADD COLUMN, no row is touched." `U:src/core/store/schema.ts:154-158`.
- DDL_V9 is `ALTER TABLE events ADD COLUMN call_id TEXT;` plus `CREATE INDEX IF NOT EXISTS idx_events_call_id ON events(call_id) WHERE call_id IS NOT NULL;`. Comment: "the host's call id of an own ctx_* call (Claude Code tool_use_id). The MCP server sees no subagent marker; the PostToolUse hook of the same call does, and names the subagent on this row." `U:src/core/store/schema.ts:160-166`.
- Migrations are an ascending list, one step per version, run in one `BEGIN IMMEDIATE`; `user_version` is set to `SCHEMA_VERSION` at the end. `U:src/core/store/schema.ts:169-199`. A DB whose version is higher than `SCHEMA_VERSION` throws `CtxError("SCHEMA_STALE", { found, want })`. `U:src/core/store/schema.ts:183-185`.
- Both columns are nullable on `events`. The `events` insert column list ends `..., accessed_at, subagent, call_id)`. `U:src/core/journal/append.ts:7-10`. Types: `subagent?: string | null` ("NULL = main session; agent stays the host id"), `call_id?: string | null`. `U:src/core/contracts/types.ts:53-54`.

### 1.2 Where `call_id` comes from

- The MCP request `_meta` key is exactly `claudecode/toolUseId`. `U:src/entries/server.ts:167` (`const CC_CALL_META = "claudecode/toolUseId";`), comment on line 166: "the call id Claude Code puts in tools/call _meta; its PostToolUse hook carries the same tool_use_id."
- The `_meta` object is `req.mcpReq._meta`. `U:src/entries/server.ts:323`.
- The server puts it into the tool context only when the agent is `claude-code` and the value is a non-empty string: `...(agent === CC_AGENT && metaString(meta, CC_CALL_META) !== undefined ? { callId: metaString(meta, CC_CALL_META) } : {})`. `U:src/entries/server.ts:358`. `metaString` returns the value only if it is a non-empty string. `U:src/entries/server.ts:78-81`.
- `ownCallRow` copies it onto the row: `call_id: ctx.callId ?? null, // D-1440-CC-SUBAGENT-1`. `U:src/core/journal/append.ts:94`. The row has `agent: project.agent`, and `subagent` is not set there (so it is NULL). `U:src/core/journal/append.ts:73-95`.
- The server writes the row with `appendEvent(db, ownCallRow(project, ctx, name, reply))`. `U:src/entries/server.ts:317`.

### 1.3 Which hook sets `subagent`, from which payload fields

- Decode (Claude Code): `if (typeof p.agent_id === "string") { ev.agentId = p.agent_id; if (typeof p.agent_type === "string") ev.agentType = p.agent_type; }`. So `agent_type` is read only when `agent_id` is a string. `U:src/adapters/claude-code.ts:163-166`. Hook `tool_use_id` becomes `tool.callId` when it is a non-empty string. `U:src/adapters/claude-code.ts:173`.
- A subagent call is defined by `agentId` alone: `return ev.agentId !== undefined && ev.agentId !== "";`. Doc comment: "Q23: presence of `agentId` alone marks a subagent call; `agentType` never does." `U:src/core/policy/subagent.ts:47-50`.
- Type string stored: `ev.agentType || SUBAGENT_NO_TYPE`, where `SUBAGENT_NO_TYPE = "subagent"` ("the subagent type stored when a subagent call names none"). `U:src/core/contracts/constants.ts:468-469`.
- The PostToolUse handler, own-tool branch (tool canonical name starts with `OWN_TOOL_PREFIX`): the comment says "the server wrote this call's row" and "the server sees no subagent marker; this hook does. It names the subagent on the server's row by call id (same detached write and spool as a journal row); it writes no row of its own." The code is `if (isSubagentCall(ev) && tool.callId !== undefined) { writeDetached(project, { t: "sub", callId: tool.callId, agent: ev.agent, subagent: ev.agentType || SUBAGENT_NO_TYPE }, "journal"); } return ALLOW;`. `U:src/core/hooks/dispatch.ts:440-449`.
- For a non-own host tool (Bash, Read, ...) the hook itself writes the row, with `subagent: isSubagentCall(ev) ? (ev.agentType || SUBAGENT_NO_TYPE) : null`. `U:src/core/hooks/dispatch.ts:473`. The row's `agent` stays the host id (`ev.agent`). `U:src/core/hooks/dispatch.ts:470`.

### 1.4 How the match works (by call id, no timing logic)

- The statement is exactly: `UPDATE events SET subagent = ? WHERE call_id = ? AND agent = ? AND subagent IS NULL`. `U:src/core/journal/append.ts:100`. Function `tagSubagent(db, callId, agent, subagent)` returns the number of rows changed, "(0 or 1)". `U:src/core/journal/append.ts:102-105`. Comment: "Only a main-session row of this host changes; no row is added, so calls and savings stay the same." `U:src/core/journal/append.ts:98-99`.
- The match keys are `call_id`, `agent` (host id) and `subagent IS NULL`. There is no time window, no retry and no wait in this code. If it changes 0 rows nothing else happens (no code path reads the count back). `U:src/core/journal/append.ts:103-105`, `U:src/core/hooks/spool.ts:75-77`.
- Op type: `{ t: "sub"; callId: string; agent: string; subagent: string }`. `U:src/core/hooks/spool.ts:24`. `runOp` for it calls `tagSubagent(db, op.callId, op.agent, op.subagent)`. `U:src/core/hooks/spool.ts:75-77`.
- Hook write path: `writeDetached` opens the project DB with a short busy wait (`HOOK_BUSY_MS`); if the lock is busy the op is written to the spool dir and applied later by the next hook write that gets the lock. `U:src/core/hooks/spool.ts:178-199`, header comment `U:src/core/hooks/spool.ts:1-5`.

### 1.5 Hook before or after the server row

- Upstream's stated ordering (DEVIATIONS): "The server commits its row before it returns the result and the host runs PostToolUse after it gets the result, so the row is there when the hook runs; a busy lock spools the op." `U:docs/architecture/DEVIATIONS.md:367`.
- Code side of that claim: `appendEvent(...)` is called at `U:src/entries/server.ts:317`, in the call handler, before the reply is returned. No code handles the hook running first; the UPDATE would match 0 rows and the row would stay `subagent` NULL (host row).
- The spool can delay the hook's tagging write. Nothing in code orders the delayed "sub" op against the server's row insert except the fact that spool files apply oldest first. `U:src/core/hooks/spool.ts:1-5`.

### 1.6 Tests that pin it

- E2E test "#1440 claude-code: a subagent's ctx_execute shows as its own row under the host in ctx_stats By agent, each call once". It calls `ctx_execute` with `_meta: { ...CC_ENVELOPE, "claudecode/toolUseId": toolUseId }`, then spawns `hook.mjs --agent claude-code` with a PostToolUse payload carrying `tool_use_id` and, for the subagent, `agent_id: "a1b2c3", agent_type: "general-purpose"`. Asserts a table line starting `| agent claude-code/general-purpose |`, a report line `"\n    general-purpose "` after `By agent (this project)`, and `This session · 2 calls`. `U:tests/0007-mcp-server.test.mjs:528-558`. It polls ctx_stats for up to 5000 ms. `U:tests/0007-mcp-server.test.mjs:549-553`.
- Hook-written subagent row test (#1437): `agent_id: "sub-1437", agent_type: "sheller"`, Bash, 160000-byte output; asserts `| agent claude-code/sheller |` and `"\n    sheller "`. `U:tests/prd10-hooks-runtime.test.mjs:608-620`.
- Migration tests: v8 keeps every row with subagent NULL (`U:tests/0002-store.test.mjs:710`), v9 keeps every row with call_id NULL (`U:tests/0002-store.test.mjs:688-707`).

### 1.7 The ctx_stats "By agent" table

Query (rows grouped per session, host and subagent; ctx_stats's own rows and `cost` rows excluded): `GROUPS = "SELECT session_id, agent, subagent, COUNT(*) AS calls, COALESCE(SUM(sandbox_bytes), 0) AS produced, COALESCE(SUM(returned_bytes), 0) AS returned FROM events WHERE ${CALLS} GROUP BY session_id, agent, subagent ORDER BY agent, session_id, subagent"`, with `CALLS = "tool IS NOT NULL AND kind <> 'cost' AND tool <> 'ctx_stats'"`. `U:src/core/tools/stats.ts:89-95`.

Sub-rows for a host: `subagentsOf` groups the host's rows where `subagent !== null`, sums per subagent name, sorts by name (plain `<` comparison). Comment: "the subagent types of one host, each with its own sum, sorted by name. The host row stays the sum of all its calls, main session and subagents together." `U:src/core/tools/stats.ts:198-204`.

Report (text block) construction, `U:src/core/tools/stats.ts:449-457`:
- Host rows: one per agent id, sum of all groups of that agent, sorted `bySaved` (most saved, then more produced, then fewer returned, then name). `U:src/core/tools/stats.ts:454`, `bySaved` at `U:src/core/tools/stats.ts:293-296` (function `bySaved`).
- `const [agentHead, ...agentLines] = table("Agent", hostRows);` and `const subLines = hostRows.map((h) => table("", subagentsOf(f.groups, h.name).map((s) => ({ ...s, name: "  " + s.name }))).slice(1));` then `lines.push("By agent (this project)", agentHead, ...agentLines.flatMap((l, i) => [l, ...subLines[i]]), "");`. `U:src/core/tools/stats.ts:455-457`. Each host line is followed directly by its subagent lines.
- Subagent name gets a two-space prefix, then `label()` adds the table's two-space indent, so the name starts 4 spaces in. Test pins `"\n    general-purpose "`. `U:tests/0007-mcp-server.test.mjs:556`.
- Row format (`table`): `"  " + label(name) + right(calls, 7) + right(made, 11) + right(sent, 11) + right(kept out, 11) + right(pct, 8) + " " + bar`, trailing whitespace trimmed. Header: `"  " + title.padEnd(21) + right("Calls",7) + right("Made",11) + right("Sent",11) + right("Kept out",11) + right("%",8)`. `U:src/core/tools/stats.ts:285-291`. `right(v,w)` is a space plus `v.padStart(w-1)`. `U:src/core/tools/stats.ts:251-253`. `label` pads to 21 and cuts names over 20 characters to 19 characters plus "…". `U:src/core/tools/stats.ts:264-267`. Widths: `STATS_LABEL_W = 21`, `STATS_LABEL_MAX = 20`, `STATS_CALLS_W = 7`, `STATS_NUM_W = 11`, `STATS_PCT_W = 8`, `STATS_ROW_BAR = 8`. `U:src/core/contracts/constants.ts:477-481,488`.
- The bar of a subagent line is scaled to the largest saving among that host's subagent rows (each host's sub-table is a separate `table()` call), not to the host table. `U:src/core/tools/stats.ts:285-287,456`.
- Calls use `count()` (en-US integer, "x.xM" from 1,000,000). Bytes use `bytes()` ("N B" below 1024, else one decimal with KB/MB/GB/TB). `pct` is one decimal plus "%". `U:src/core/tools/stats.ts:237-258`.

Example rendering. Layout computed from the format above (numbers are illustrative, not from a test):

```
By agent (this project)
  Agent                  Calls       Made       Sent   Kept out       %
  claude-code                3   200.0 KB     5.0 KB   195.0 KB   97.5% ████████
    general-purpose          1    40.0 KB     1.0 KB    39.0 KB   97.5% ████████
```

A real host line pinned by a test (no subagent): `"  codex                      1     8.8 KB      500 B     8.3 KB   94.4%"`. `U:tests/prd12-stats-purge.test.mjs:257-259`; the test asserts the heading as `"By agent (this project)\n  Agent "`.

Markdown table below the report (for agents): header columns `Scope | Produced | Returned | Saved | Reduction %` (`STATS_COLUMNS`, `U:src/core/contracts/constants.ts:467`); rows `session`, `project`, `all-time`, then per host `agent <host>` followed by `agent <host>/<subagent>` rows. Row format `"| " + [label, produced + " B", returned + " B", saved + " B", pctOrNoData].join(" | ") + " |"`; zero calls gives `STATS_NO_DATA = "no data — no tool calls recorded yet"` in the last cell. `U:src/core/tools/stats.ts:219-222,503-516`, `U:src/core/contracts/constants.ts:470`. Hosts are the sorted union of agents seen and the calling agent. `U:src/core/tools/stats.ts:504`. Summary first line: `ctx_stats: ${allTimePct}% kept out all-time, ${sessionPct}% this session.` `U:src/core/contracts/constants.ts:464-466`. Reply is `summary + "\n\n```text\n" + report + "\n```\n\n" + mdTable`, capped at `OUTPUT_CAP` (16384). `U:src/core/tools/stats.ts:518-520`.

### 1.8 D-1437 "replaced Read/Grep/WebFetch calls write an index row"

- Before: a clean (non-error) Read/Grep/WebFetch had no journal row (A25: `journalKind` returns null). `U:src/core/hooks/dispatch.ts:398-404`, `U:docs/architecture/modules/09-hooks.md:208`.
- Now: `const k = kind ?? (replaced ? "index" : null); if (k === null) return;`. `U:src/core/hooks/dispatch.ts:463-464`. Comment: "a clean call with no journal kind of its own (A25) that the hook replaced gets one "index" row, so ctx_stats counts what it kept out (PRD §12). Its body stays "": the source row already holds the whole text." `U:src/core/hooks/dispatch.ts:456-461`.
- Fields of that row: `kind: "index"`, `tool: tool.canonicalName`, `key: path ?? tool.canonicalName` (path from the edit-path keys of the tool input), `path`, `ok: result.isError ? 0 : 1`, `exit_code: exitCodeOf(text)`, `bytes: result.bytes`, `body: ""` for index, `turn: ev.turn ?? 0`, `sandbox_bytes: result.bytes`, `returned_bytes: returned`, `subagent` as in 1.3. `U:src/core/hooks/dispatch.ts:469-474`.
- `returned_bytes` is the replacement's byte length when the hook replaced and the encode succeeded, else `result.bytes`: `journal(replaced ? Buffer.byteLength(decided.output) : result.bytes, replaced)` where `replaced = encoded && decided.kind === "replace"`. The row is written after the decision and encode stage (D-STATS-RET-1, -3). `U:src/core/hooks/dispatch.ts:484-488`. A call let through whole writes no row. `U:docs/architecture/modules/09-hooks.md:208`.
- If `postReplace` throws, `journal(result.bytes, false)` is called, so for a kind-less call no row is written (k null). `U:src/core/hooks/dispatch.ts:478-482`.
- The ctx_stats "hook" line counts rows where a host row sent fewer bytes than it made (`REPLACED`); see `U:src/core/tools/stats.ts:114` (`REPLACED`: `returned_bytes < sandbox_bytes`; comment "D-STATS-VALUE-1. Hook work: a host row that sent fewer bytes to the chat than it made is an output the PostToolUse hook replaced").
- Deviation record: `U:docs/architecture/DEVIATIONS.md:360`. Stated repro: "2 of 4 replaced 40 KB outputs missing". Test: `U:tests/prd10-hooks-runtime.test.mjs:595-606` ("a replaced Read journals a row with its bytes, and ctx_stats shows the saving").

## 2. C11 doctor

Doctor is the `ctx_doctor` MCP tool, `readOnly: false` ("D8 heal is the one write (ADR-0010)"). `U:src/core/tools/doctor.ts:263-269`. Input schema is an empty strict object. `U:src/core/tools/doctor.ts:46`. It never returns `isError`: "a broken check is a row, not a tool error." `U:src/core/tools/doctor.ts:3`.

Note: the ADR lists D1..D10 plus D5b (`U:docs/architecture/adr/0010-doctor-and-upgrade.md:39-51`), but the code runs 12 rows: `DOCTOR_CHECK_ORDER = ["D1","D2","D3","D4","D5","D5b","D6","D7","D8","D9","D10","D11"]`. `U:src/core/contracts/constants.ts:555`. Labels: D1 "version", D2 "node", D3 "host config", D4 "old entries", D5 "hook round trip", D5b "double-fire", D6 "MCP", D7 "project and worktree", D8 "context.db", D9 "index", D10 "enforcement mode", D11 "shell". `U:src/core/contracts/constants.ts:556-559`.

### 2.1 Statuses and output format

- Row statuses used: PASS, WARN, FAIL, UNKNOWN. A check that throws becomes UNKNOWN with the error text (`guard`). `U:src/core/tools/doctor.ts:53-60`.
- Table header `| Check | Status | Detail | Fix |` and rule `|---|---|---|---|`. `U:src/core/contracts/constants.ts:561-562`. Row line: `"| " + [row.id + " " + row.label, row.status, row.detail, fix].join(" | ") + " |"`. `U:src/core/ops/report.ts:52-55`. Fix cell: empty for PASS; for FAIL it is `FAIL ${host}: ${check} — ${cause}. Fix: ${command}` (`DOCTOR_FAIL_LINE`); for WARN/UNKNOWN it is `"Fix: " + fixCommand` or empty. `U:src/core/ops/report.ts:46-50`, `U:src/core/contracts/constants.ts:572-574`.
- After the rows: `Run in a terminal: <command>` (`REPORT_COMMAND_PREFIX`), then sorted `env.<KEY>: <value>` lines. `U:src/core/ops/report.ts:58-66`.
- Reply layout: environment line first (`Environment: ...`), then the table, then a `Docs: ` link for the first FAIL (else first non-PASS) row, then info lines, then, if any row FAILed, the issue-report notes. `U:src/core/tools/doctor.ts:205-236`. Docs link: `https://contextmode.ai/docs/engine/doctor?utm_source=ctx_doctor&utm_medium=doctor&utm_content=<check>#checks`. `U:src/core/contracts/constants.ts:1107-1112`.
- Cap: `REPORT_CAP = 4096`. Over the cap, the whole report is indexed under the label `ctx_doctor:report` and the reply keeps the header, the FAIL rows that fit, the command line and a pointer: `Rows not shown here are stored in full. Read them with: ctx_search({queries:["FAIL","PASS","UNKNOWN"], source:"ctx_doctor:report"})`. `U:src/core/contracts/constants.ts:21,569-571`, `U:src/core/tools/doctor.ts:236-248`, `U:src/core/ops/report.ts:71-87`.
- Command line closing: `context-mode ${failed ? "setup" : "doctor"} --agents <agent>`. `U:src/core/tools/doctor.ts:212-214`.
- With no resolvable project, D7 is FAIL ("Project source <kind> is missing", fix "restart the agent in the correct directory") and D3, D5, D5b, D8, D9 are UNKNOWN with "runs once the project resolves; D7 names the project source". `U:src/core/contracts/constants.ts:630-632`, `U:src/core/tools/doctor.ts:168-189`.
- Doctor does not write files except: D8 heal (2.3), and, when any row FAILs, a report file `~/.context-mode/reports/doctor-<utc>.md` (comment in constants) written through `resolveConfigDir(env)` + `reports`. `U:src/core/ops/doctor-issue.ts:242-253` (`writeIssueReport`), `U:src/core/contracts/constants.ts:1117`.

### 2.2 Per-check list

Cost bounds named below come from constants and code; none of the checks has a single global time budget.

| Id | What it checks | Texts (verbatim) |
|---|---|---|
| D1 | Installed version vs latest of its channel. Source order: npm dist-tags (`https://registry.npmjs.org/-/package/context-mode/dist-tags`), only if npm fails `git ls-remote --tags --refs <RELEASE_REPO_URL> "v*"`. Dev build (no `BUNDLE_SHA`) is UNKNOWN. Each network step has a 10000 ms timeout (`DOCTOR_GIT_TIMEOUT_MS`). `U:src/core/ops/doctor-env.ts:180-206`, `U:src/core/contracts/constants.ts:751,577-615` | Prefix `<version> (<7-char sha>): `. PASS `latest <tag> on <source>`; PASS ahead `ahead of <tag> on <source> (<latest>)`; WARN `update available, <tag> on <source> is <latest>` with the host update command as fix; UNKNOWN `dev build: source checkout; release builds stamp the sha`, `latest unknown, no version in package.json`, `latest unknown, <npm cause>; <git cause>`. Sources: `npm`, `GitHub tags`. `U:src/core/contracts/constants.ts:565-583` |
| D2 | Node at or above `NODE_MIN = "24.15.0"` and `node:sqlite` loads; notes a Bun runtime. `U:src/core/ops/doctor-env.ts:249-257`, `U:src/core/contracts/constants.ts:217` | FAIL `Context Mode needs Node 24.15.0 or newer; you have <v>` fix `nvm install 24, or install it from https://nodejs.org`; FAIL `node:sqlite failed to load` fix `run ctx_doctor`; PASS `ok` or `running under Bun <v>`. `U:src/core/contracts/constants.ts:612-617` |
| D3 | Host config compared as data: MCP entry, hook entries, hook timeout. Claude Code is marketplace mode: several installs for the project is a FAIL. `U:src/core/ops/doctor-config.ts:402-418` | FAIL `wrong: <parts>` (parts from `MCP entry`, `hook entries`, `hook timeout`), fix `context-mode setup --agents <agent>` when the MCP entry is wrong, else `run ctx_upgrade`; FAIL `pick one install for this project: <paths>` fix `remove the extra install: claude plugin uninstall <key> --scope <scope>` joined by ` or `; PASS `ok`. `U:src/core/contracts/constants.ts:755-757,782-784,618` |
| D4 | v1 leftovers. WARN (never FAIL) with the joined reasons `"; "` and fix `run ctx_upgrade`; a lone old temp file is PASS with the finding as detail. `U:src/core/ops/doctor-config.ts:488-496` | detail = reasons joined by `; `; example reason `old context-mode temp file context-mode-* under the OS temp dir: report only, safe to keep`. `U:src/core/contracts/constants.ts:1029` |
| D5 | Hook round trip (see 2.4) | see 2.4 |
| D5b | Double fire: repo `.claude/settings.json` has a non-empty `hooks` block and `.vscode/settings.json` has `chat.useClaudeHooks: true`. Only evaluated for claude-code and vscode. `U:src/core/ops/doctor-config.ts:509-517` | FAIL `both Claude Code hooks and VS Code chat.useClaudeHooks are active for this repo`, fix `disable chat.useClaudeHooks or the Claude Code hooks block`. `U:src/core/contracts/constants.ts:623-624` |
| D6 | MCP: client name or protocol version present on the request. `U:src/core/ops/doctor-env.ts:262-267` | PASS `ok`; UNKNOWN `no clientInfo or protocolVersion on the request` (never FAIL). `U:src/core/contracts/constants.ts:629` |
| D7 | `ctx.project.source` equals the adapter's declared project source (Claude Code: `env:CLAUDE_PROJECT_DIR`). `U:src/core/ops/doctor-env.ts:283-289`, `U:src/adapters/table.ts:32` | FAIL `resolved project source <got> does not match the host's actual cwd`, fix `restart the agent in the correct directory`. `U:src/core/contracts/constants.ts:630-631` |
| D8 | `context.db`: see 2.3 | see 2.3 |
| D9 | Counts: see 2.5 | see 2.5 |
| D10 | Enforcement mode: the adapter's `denyChannel`; always PASS for Claude Code (`deny-reason`). `U:src/core/ops/doctor-env.ts:312-317`, `U:src/adapters/table.ts:34` | PASS `enforcement mode: deny-reason`. `U:src/core/contracts/constants.ts:849` |
| D11 | (not in the ADR table) the shell `ctx_execute` starts: `sh` on PATH for POSIX; also WARN when a sandbox language has an unreadable PATH candidate. `U:src/core/ops/doctor-env.ts:320-338` | PASS `sh: <path>`; FAIL `no sh on PATH` fix `install sh or add it to PATH`; WARN `<lang> not found, unreadable on PATH: <paths>` fix `install <lang>, or turn off its app alias and PATH entry that cannot be read`. `U:src/core/contracts/constants.ts:861-866` |

ADR column text for each check (the ADR table) is at `U:docs/architecture/adr/0010-doctor-and-upgrade.md:39-51`. The ADR statement: "Doctor never writes files, never installs anything, and never spawns on a timer — except the one exception in D8 below." `U:docs/architecture/adr/0010-doctor-and-upgrade.md:37`.

### 2.3 D8 context.db and the heal path

Checks, in `checkDb` (`U:src/core/ops/doctor-db.ts:84-117`). The DB opens read-only through `openReadOnlyHandle`; it never migrates and never creates a missing file. `U:src/core/ops/doctor-db.ts:4-6`.
1. Orphan WAL: `context.db` missing while `-wal` or `-shm` exist gives FAIL `context.db is gone, its WAL files are still here: <path> (<n> bytes), ...` with fix `run ctx_doctor once; it keeps these files in a dated folder and starts a new index`. `U:src/core/ops/doctor-db.ts:73-88`, `U:src/core/contracts/constants.ts:657-658`.
2. No `context.db`: PASS `ok` (doctor never creates it). `U:src/core/ops/doctor-db.ts:89-90`.
3. `node:sqlite` fails to load: UNKNOWN `node:sqlite failed to load`. `U:src/core/ops/doctor-db.ts:91-92`.
4. `PRAGMA user_version` read, then `PRAGMA integrity_check` must return exactly one row `ok` (`INTEGRITY_OK = "ok"`, `PRAGMA_INTEGRITY_CHECK = "PRAGMA integrity_check"`). A SQLITE_CORRUPT or SQLITE_NOTADB error counts as an integrity failure. `U:src/core/ops/doctor-db.ts:52-71,96-109`, `U:src/core/contracts/constants.ts:648-650,848`. FTS5 integrity is not checked in the code (the ADR table mentions it).
5. Order of verdicts when more than one applies: integrity failure first ("Both failed: the integrity cause shows, because the heal runs first; stale shows next run"). `U:src/core/ops/doctor-db.ts:105-106`.
   - integrity failed: FAIL `integrity_check failed`, fix `doctor will heal context.db on the next run`. `U:src/core/contracts/constants.ts:646-647`.
   - `user_version` above `SCHEMA_VERSION`: FAIL with the "newer schema" wording below.
   - `user_version` below: FAIL `stale schema (v<got>, expected v<want>)`, fix `run ctx_upgrade`. `U:src/core/contracts/constants.ts:633,575`.
   - otherwise PASS `ok`.
   - neither check could run (busy, permission): UNKNOWN with the error message. `U:src/core/ops/doctor-db.ts:110-113`.

"Newer schema" wording (D-1425-D8-NEWER-1), `U:src/core/contracts/constants.ts:634-645`:
- Detail: `context.db is v<got> from a newer context-mode; this copy<" " + version><" (" + 7-char sha + ")"> at <bundleDir> reads v<want>, your data stays as it is`. Without self info the copy text is `this copy`.
- Fix: `update or remove the older context-mode at <bundleDir> with its own install command, then restart the agent` (without self: `update or remove the older context-mode with its own install command, then restart the agent`).
- Comment: the store never downgrades; the DB stays as it is.

Heal, `U:src/core/tools/doctor.ts:150-163` and `U:src/core/ops/db-heal.ts`:
- Doctor heals automatically in the same `ctx_doctor` call. It does not ask. After all rows are built, if `integrityFailed`, "Step 7: the sole write" runs `healD8` and replaces the D8 row. (So the row text "doctor will heal context.db on the next run" is replaced in the same reply by the heal result.) `U:src/core/tools/doctor.ts:157-163`.
- `healD8` first lists live owners of the project (`listLiveOwners`). "This process holds the WAL checkpoint ownership" means exactly one live owner and it is this server's id. `U:src/core/ops/db-heal.ts:87-94`. Own server id is found from the owner file whose PID equals `process.pid`; none gives `""`. `U:src/core/tools/doctor.ts:105-114`.
- If this server is the sole live owner: `healLossless(dbPath)`.
  1. Remove any stale `<db>.heal` file (`HEAL_TMP_SUFFIX = ".heal"`).
  2. Open the DB read-only (with `queryOnly: false`) and run `VACUUM INTO ?` into `<db>.heal`.
  3. Open the copy, run `REINDEX`, then `PRAGMA journal_mode = WAL`, then `PRAGMA integrity_check` must be the single row `ok`, else throw `CtxError("DB_CORRUPT")`; close the copy.
  4. Remove `<db>-wal` and `<db>-shm` (they hold nothing the copy lacks; leaving them would replay stale frames).
  5. `renameWithRetry(tmp, dbPath)` (atomic swap).
  6. In `finally`, remove the temp file.
  `U:src/core/ops/db-heal.ts:44-75`. On success the row becomes PASS with detail `healed (lossless)` and no fix. `U:src/core/ops/db-heal.ts:95-99`, `U:src/core/contracts/constants.ts:648`.
- Fallback, when there are zero or several live owners, another server owns the WAL, or `healLossless` throws (the catch swallows the error): `renameAside` renames `context.db`, `-wal` and `-shm` (those that exist; suffix list `["", "-wal", "-shm"]`) to `<file>.<ts>.bak`, with `<ts>` = `Date.now()` as a string; then `openDb(project)` recreates an empty DB. `U:src/core/ops/db-heal.ts:77-85,103-105`, `U:src/core/contracts/constants.ts:868-870`. The row stays FAIL with detail `healed by recreate — old data kept at context.db.<ts>.bak` and keeps the original fix text. `U:src/core/ops/db-heal.ts:105`, `U:src/core/contracts/constants.ts:649`.
- Orphan WAL heal (`healOrphan`): moves the `-wal`/`-shm` whole and unchanged into a new folder `<projectDir>/orphan-<UTC stamp>/` (stamp like `20261103T120102Z`, with `-<n>` suffix if the name exists), then `openDb` creates a new `context.db`. Row stays FAIL with detail `moved the WAL files of the missing context.db, whole and unchanged, to <dir>: <path> (<n> bytes), ...; new index at <dbPath>; the old WAL is kept there, to restore it put the original context.db back next to it` and fix `run ctx_doctor again; D8 then reads PASS`. If a move fails, the row detail gets `; moving them aside failed: <cause>` appended. `U:src/core/ops/db-heal.ts:108-149`, `U:src/core/contracts/constants.ts:652-663`.
- Heal runs under `guard`, so a heal error shows as UNKNOWN with the cause. `U:src/core/tools/doctor.ts:159`.
- Test list in the ADR: "`context.db` starts corrupt and ends healed with zero data loss on the non-corrupt rows". `U:docs/architecture/adr/0010-doctor-and-upgrade.md:93`.

### 2.4 D5 hook round trip

`checkHookRoundTrip`, `U:src/core/ops/doctor-hook.ts:280-337`.
- What runs: `node <bundleDir>/hook.mjs --agent <id>` (`HOOK_ENTRY_FILE = "hook.mjs"`, from the bundle directory) with the agent's recorded payload on stdin. `U:src/core/ops/doctor-hook.ts:313-320`, `U:src/core/contracts/constants.ts:564`.
- Fixture: `<bundleDir>/fixtures/hook-roundtrip.json`, one JSON object keyed by agent id, each entry `{event, payload}`. `U:src/core/contracts/constants.ts:560-563`, `U:src/core/ops/doctor-hook.ts:66-83`. The payload's cwd key (`cwd`; `directory` for OpenCode) is overwritten with the project worktree so the hook finds a repository. `U:src/core/ops/doctor-hook.ts:85-93`. Fixture problems are UNKNOWN: `hook fixture <file> is absent: the round trip needs it`; `the hook fixture file <file> failed to parse: <cause>`; `no recorded fixture for <agent>: the hook fixture file <file> records payloads for <keys> only`. `U:src/core/contracts/constants.ts:1114-1116,622`.
- Asserted shape ("native shape"): exit code 0 or 2, not killed, and stdout empty or valid against the host's own reply schema for that event (`tests/fixtures/host-schemas/<agent>.json`, checked by `replyErrors`). Failure: FAIL `hook output is not the agent's native shape`, fix `run ctx_upgrade`. `U:src/core/ops/doctor-hook.ts:95-102,322`, `U:src/core/contracts/constants.ts:827,846`. The Claude Code schema describes `updatedToolOutput` only as `{"description": "the tool's own output object"}`, so the generic check does not constrain its shape. `U:tests/fixtures/host-schemas/claude-code.json:97-99`.
- Cost: hook wall time minus bare `node -e ""` wall time, taking the fastest of pairs (D-D5-BARE-1). Pairs: minimum 3, up to 9 while the estimate is over the bound. `U:src/core/ops/doctor-hook.ts:43-47,306-329`. Bound: `max(HOOK_P95_MS = 40, round(D5_BARE_SHARE = 0.5 x fastest bare node start))`. `U:src/core/ops/doctor-hook.ts:327`, `U:src/core/contracts/constants.ts:157,837`. Over the bound: FAIL `hook round trip took <ms> ms over bare node, over <bound> ms`, fix `run ctx_upgrade`. Over 40 ms but inside the bound: PASS `hook adds <ms> ms to a <bare> ms node start, inside <bound> ms (half a start): node starts slowly on this machine`. Otherwise PASS `ok`. `U:src/core/contracts/constants.ts:838-841`, `U:src/core/ops/doctor-hook.ts:330,335-336`.
- Timeout per hook run and per bare-node run: `HOOK_TIMEOUT_MS = 5000` (default; the host limit). `U:src/core/ops/doctor-hook.ts:297`, `U:src/core/contracts/constants.ts:160`. Maximum node starts for the timing part: up to 9 hook runs plus 9 bare runs.
- Extra Claude Code probes, run after the timing passes, each a hook run with the same 5000 ms limit, each with `HOME` in a fresh temp dir (probe writes nothing to the user's store). `U:src/core/ops/doctor-hook.ts:104-218,331-334`:
  1. PostToolUse Read of `READ_PROBE_LINES = 4 * ceil(4096 / 40)` lines in Claude Code's Read shape; `updatedToolOutput`, if present, must be `{type:"text", file:{filePath: string, content: string, numLines, startLine, totalLines: numbers}}`. Failure detail: `PostToolUse Read replace is not Read's output shape {type:"text", file:{filePath, content, numLines, startLine, totalLines}}: Claude Code drops it and shows a hook warning`. `U:src/core/ops/doctor-hook.ts:107-130`, `U:src/core/contracts/constants.ts:834`.
  2. Same Read with `offset: 1, limit: <lines>`; must produce no `updatedToolOutput`. Failure: `PostToolUse Read with offset/limit over the replace trigger came back replaced: a bounded Read must reach the model whole`. `U:src/core/contracts/constants.ts:830`.
  3. PreToolUse Read of a PNG (signature plus 16385 bytes); must not be denied. Failure: `PreToolUse Read of a PNG over the one-read limit came back denied: an image Read must reach the model as an image block (#1321)`. `U:src/core/contracts/constants.ts:833`.
  4. PreToolUse Read of a skill reference file over 16384 bytes under a temp `CLAUDE_CONFIG_DIR`; must not be denied. Failure: `PreToolUse Read of a skill file over the one-read limit under the agent's own config dir came back denied: skill and rule files must reach the model whole (#1326)`. `U:src/core/contracts/constants.ts:832`.
  All four give FAIL with fix `run ctx_upgrade`. `U:src/core/ops/doctor-hook.ts:334`.
- Hook error log note appended to the D5 detail when `hook-errors.log` has a last line (see 2.6): `; last hook error <ts> at <stage> (<label>), stack in hook-errors.log` when the line's `ts` is at or after the start of this doctor run, else `; past hook error <ts> at <stage> (<label>), before this run, stack in hook-errors.log`. `U:src/core/tools/doctor.ts:94-99`, `U:src/core/contracts/constants.ts:327-329`.

### 2.5 D9 index counts and "empty index"

- `SELECT count(*) FROM sources` and `SELECT count(*) FROM chunks` on the project DB, opened read-only. Always PASS with detail `<n> sources, <m> chunks indexed`. `U:src/core/ops/doctor-db.ts:119-135`, `U:src/core/contracts/constants.ts:667`.
- No `context.db`: PASS `0 sources, 0 chunks indexed`. Comment: "Empty is valid but never reads as healthy-and-populated (#1014): PASS with the zero counts." `U:src/core/ops/doctor-db.ts:120-121`.
- Counts are for the whole project DB (one DB per project, not per scope). `U:src/core/ops/doctor-db.ts:3`. (The ADR says "per scope"; the code counts one total.)
- node:sqlite load failure: UNKNOWN `node:sqlite failed to load`; a count error (corrupt or stale DB) is UNKNOWN with the message. `U:src/core/ops/doctor-db.ts:122-132`.

### 2.6 hook-errors.log

- Path: `<data root>/hook-errors.log` where the data root is `$CONTEXT_MODE_DATA_DIR` if set and non-empty, else `<home>/.context-mode`; `""` when neither is known. `HOOK_ERROR_LOG_FILE = "hook-errors.log"`. Format: one JSON line per failure, append only. `U:src/core/hooks/fallback.ts:49-55`, `U:src/core/contracts/constants.ts:305`.
- D5 (the table row) reads only the last well-formed line (`{ts, stage, label}` all strings) from the last `HOOK_LOG_TAIL_BYTES = 65536` bytes. It scans from the end and skips non-JSON lines. No age filter is applied when reading; the "past" label comes from comparing `ts` to the doctor run start. `U:src/core/hooks/fallback.ts:80-105`, `U:src/core/contracts/constants.ts:306`, `U:src/core/tools/doctor.ts:94-99`.
- The issue report file (written only when a row FAILs) has a `Hook errors` section: `hook-errors.log, last 50 lines (UTC):` then a code fence with the tail. `DOCTOR_LOG_TAIL_BYTES = 262144` (256 KiB) is read from the end; blank lines dropped; if the read starts mid-file the first (partial) line is dropped; then the last `DOCTOR_HOOK_LOG_LINES = 50` lines are kept and each passes through `maskLine` (secret masking, `<masked>`). No age filter. Missing file: `(<path or hook-errors.log> holds zero lines)`. Read error: `hook-errors.log read: <message>`. `U:src/core/ops/doctor-issue.ts:104-122,209`, `U:src/core/contracts/constants.ts:1149,1157,1175`.
- The tail section is not part of the table reply; it lives in the report file only. `U:src/core/tools/doctor.ts:219-225`.

## 3. H13 PostToolUse replacement shape (Claude Code)

- The comment, verbatim, `U:src/adapters/claude-code.ts:182-187`:
  ```
  // D-M7-SV-1: Claude Code checks updatedToolOutput against the tool's own output schema and keeps the
  // original output on a mismatch ("does not match Bash's output shape; using original output"). Bash
  // output is an object {stdout, stderr, interrupted}, so a bare string never reached the model.
  // D-R33-CC-SHELL-1 (claude-code-1): the shell replace is the host's own object with stdout and stderr swapped, so
  // interrupted, returnCodeInterpretation and the rest reach the model as the host made them. The persisted-output fields go:
  // the replace stands for the whole output, and its pointer names the file (D-CC-POINTER-6, PERSISTED_FILE_LINE).
  ```
- Bash replacement object, `replaceShape`, `U:src/adapters/claude-code.ts:188-193`: for canonical name `Bash` it removes `persistedOutputPath` and `persistedOutputSize` from the host's own response object and returns `{ interrupted: false, ...host, stdout: output, stderr: "" }`. The spread of `host` comes after `interrupted: false`, so a host-supplied `interrupted` wins; `stdout` and `stderr` always come last. `shape` is `ev.result?.shape` (the host's `tool_response` object; with none, `{}`).
- When the Bash result has no `shape` (not an object with a string `stdout` or `stderr`), the Bash branch still returns `{ interrupted: false, stdout: output, stderr: "" }`. `U:src/adapters/claude-code.ts:189-192`. `isShellShape` is true when `stdout` or `stderr` is a string. `U:src/adapters/claude-code.ts:108-111`. PowerShell is canonicalised to Bash. `U:src/adapters/claude-code.ts:257-258` (D-CC-PWSH-1 line in `decode`).
- Other tools: if the host object has a text slot, the replace is the host's own object with only the text field swapped (`slot.put`); an MCP result (`blocks`) gets `[{ type: "text", text: output }]`; else a bare string. `U:src/adapters/claude-code.ts:194-198`. Text slots from the 2.1.274 binary outputSchema: Read `{type:"text", file:{filePath, content, numLines, startLine, totalLines}}`, Grep content `{mode:"content", content,...}`, Grep files and Glob `{filenames: string[], numFiles,...}`, WebFetch `{result, url, code,...}`. `U:src/adapters/claude-code.ts:58-62`. A non-Bash object with no text slot is marked `keep` (not replaced). `U:src/adapters/claude-code.ts:132-155` (`readResult`).
- Encode: output is `{"hookSpecificOutput":{"hookEventName":"PostToolUse","updatedToolOutput":<replaceShape>}}`, exit 0, only when the adapter has a replace channel and the event is PostToolUse. `U:src/adapters/claude-code.ts:201-214`.
- Runtime checks of the replacement shape: the only one in doctor is the D5 Read probe (2.4 item 1), where the code comment says `D-D5-READ-SHAPE-1 (#1304): "D5 passes because the round trip does not check the shape of updatedToolOutput for Read"`. `U:src/core/ops/doctor-hook.ts:104-130`. There is no D5 probe for a Bash replacement shape, no probe for Grep/Glob/WebFetch, and no check at hook run time that the object matches the host schema. The generic host-schema fixture treats `updatedToolOutput` as an unconstrained description. `U:tests/fixtures/host-schemas/claude-code.json:97-102`. The Claude Code schema fixture also names `updatedMCPToolOutput` ("an MCP tool's own output"). Same lines.
- Related prose: `U:docs/algorithms.md:134-137` ("Claude Code ignores a replace that does not match the Bash output shape `{stdout, stderr, interrupted}`, so the adapter builds that shape (D-M7-SV-1)"). Constants for the replace path: `REPLACE_TRIGGER_BYTES = 4096` (a constant, no env). `U:src/core/contracts/constants.ts:33`.

## 4. C12 size cap and retention (`store/cleanup.ts`)

Constants (`U:src/core/contracts/constants.ts:167,172-174`):
- `MS_PER_DAY = 86400000`.
- `RETENTION_IDLE_DAYS = 30` ("row-level, age since last access").
- `RETENTION_SIZE_CAP_BYTES = 524288000` ("500 MB per project").
- `PROJECT_DEAD_IDLE_DAYS = 14` ("project-level sweep, dead owner").

### 4.1 `cleanupProject(db, configDir)`: `U:src/core/store/cleanup.ts:32-67`

- Runs inside one `withWrite`. If any live owner exists for this project key (`listLiveOwners(configDir, projectKey).length > 0`), it returns `{ deletedSources: 0, deletedProject: false }` and deletes nothing: "no row maps a session to a server, so a live owner keeps every session warm". `U:src/core/store/cleanup.ts:35-36`.
- Idle step: delete every `sources` row with `accessed_ts < now - 30 days` (`SELECT id FROM sources WHERE accessed_ts < ?`). `U:src/core/store/cleanup.ts:39-45`.
- Size cap step bytes counted: `SUM(bytes_total)` over `sources`, plus the bytes of the `line_units` rows, `SUM(LENGTH(CAST(body AS BLOB))) GROUP BY source_id`. Comment: "D-R4-RETENTION-1: the cap counts the source bytes and the line units' bytes (the units are stored text too)." Chunk text in `chunks` and `chunks_tri` is not counted separately; `events` rows are not counted. `U:src/core/store/cleanup.ts:47-52`.
- If the total is over 524288000: sources are read `ORDER BY accessed_ts ASC, id ASC` and deleted one by one until the total is at or below the cap. After each delete the total drops by that source's `bytes_total` plus its unit bytes. The comparison is `totalBytes > cap` to start and `totalBytes <= cap` to stop. `U:src/core/store/cleanup.ts:53-63`.
- What a delete removes: `DELETE FROM sources WHERE id = ?` then `deleteChunkRows(raw, {sourceId})`, which removes the source's rows from `chunks_tri` (FTS5 'delete' with the chunk text), `line_units` and `chunks`, and clears the unit span on the source row (the row is already deleted). `U:src/core/store/cleanup.ts:26-30`, `U:src/core/store/fts.ts:176-196`. `events` rows are never deleted by cleanup. The open project's own DB is never deleted by this function (A-S7). `U:src/core/store/cleanup.ts:64-65`.
- Unlike the spec text, the code does not exempt individual sessions from the cap; the only exemption is the whole-project live-owner early return. (The spec wording is at `U:docs/architecture/modules/02-store.md:286-288`; DEVIATIONS D-M1-T7-1 records that no row maps a session to a server. `U:docs/architecture/modules/DEVIATIONS.md:117`.)

### 4.2 Which column, and when it is updated

- Column: `sources.accessed_ts` (integer Unix ms), indexed by `idx_sources_accessed`. `U:src/core/store/schema.ts:62,64`.
- Written at source insert only: `INSERT INTO sources(..., created_ts, created_at, accessed_ts) VALUES (..., :created_ts, :created_at, :created_ts)`, so `accessed_ts` starts equal to `created_ts`. `U:src/core/store/fts.ts:18-21`.
- No code in `src/` updates `accessed_ts` after insert. A search for `accessed_ts` across `src/` finds only the schema, the insert, and `cleanup.ts`; `UPDATE sources` appears only for label rewrite (schema v6) and `unit_lo`/`unit_hi`. `U:src/core/store/fts.ts:186,194,852`, `U:src/core/store/schema.ts:139,149`. So a ctx_search hit does not touch it, and re-indexing writes a new source row with a new `accessed_ts` rather than updating one.
- The spec says otherwise: `accessed_ts INTEGER NOT NULL -- bumped on every ctx_search hit against this source; drives retention`. `U:docs/architecture/modules/02-store.md:151`. The code does not implement that bump (see the previous bullet).
- `events.accessed_at` also exists but cleanup does not use it. `U:src/core/store/schema.ts:46`.

### 4.3 When cleanup runs

- Once per server process, on the first successful project DB open, never on a timer and never at boot: `let cleaned = false; // D-M1-11: cleanup runs once per process, never on a timer`. `U:src/entries/server.ts:259-264`.
- Order inside `openOwn`: `openDb`, then `cleanupProject(db, configDir)` (before this server's own owner file is written, "else its live-owner check always sees us"), then `writeOwnerPid`, then `sweepDeadProjects(configDir)`; `cleaned = true` is set after the first. `U:src/entries/server.ts:269-288`. If `cleanupProject` throws, the DB is closed and the open fails. `U:src/entries/server.ts:275-281`.
- Nothing in the hooks calls it (grep for `cleanupProject|sweepDeadProjects` in `src/` finds only `cleanup.ts` and `entries/server.ts`).
- Deviation record: `U:docs/architecture/modules/DEVIATIONS.md:105`.

### 4.4 14-day dead-project sweep (`sweepDeadProjects(configDir)`): `U:src/core/store/cleanup.ts:117-138`

- Scans every directory under `<configDir>/projects/`. A missing directory returns `[]`.
- For each project: opens its `context.db` with migrations applied (`openForSweep`; throws `DB_GONE` if only WAL/SHM exist). In one `withWrite` it decides "dead" = no live owner AND last access older than `now - 14 days`. If dead, after closing the DB it removes the whole project directory recursively. `U:src/core/store/cleanup.ts:75-115`.
- Last access = `MAX(MAX(sources.accessed_ts), MAX(events.created_at))`, each defaulting to 0; an empty project is 0 (so it is dead after any cutoff). `U:src/core/store/cleanup.ts:91-99`.
- A project that errors (corrupt or busy) is skipped with `console.error("context-mode: cleanup skipped project " + entry.name + ": " + message)`, never deleted; the loop goes on. `U:src/core/store/cleanup.ts:130-135`.
- A live owner keeps a project whatever its age. `U:src/core/store/cleanup.ts:101-102`.
- So the whole-project sweep deletes everything in the project directory (DB, WAL, owners dir, spool, backups, anything else there), not rows. `U:src/core/store/cleanup.ts:113`.
- The ADR text: "Rows in the content store age out by time since last access, not time since creation ... A row is exempt from aging while a still-open session holds it". `U:docs/architecture/adr/0010-doctor-and-upgrade.md:78`.

### 4.5 Tests that pin cap behaviour (`U:tests/0002-store.test.mjs`)

- `"cleanupProject enforces RETENTION_SIZE_CAP_BYTES by deleting the oldest-accessed source first"`: inserts a source of `bytes_total = RETENTION_SIZE_CAP_BYTES` with `accessed_ts = now - 1000` and a 1000-byte source at `now`; expects `deletedSources >= 1` and remaining `SUM(bytes_total) <= cap`. `U:tests/0002-store.test.mjs:1085-1101`.
- `"D-R4-RETENTION-1: RETENTION_SIZE_CAP_BYTES counts line_units bytes: a source with big units is deleted"`: one `line_units` row of `cap + 10` bytes for the older source; expects at least one deletion and that source's line units gone. `U:tests/0002-store.test.mjs:1195-1215`.
- Idle and live owner: `U:tests/0002-store.test.mjs:1051-1082` (rows older than `RETENTION_IDLE_DAYS` deleted with no live owner; a live owner keeps rows whatever the age).
- Dead-project sweep: `U:tests/0002-store.test.mjs:1103-1180` (live owner kept; dead PID and last access older than `PROJECT_DEAD_IDLE_DAYS` deleted; inside the window kept; corrupt DB skipped without aborting the loop).
- Constant values pinned: `RETENTION_IDLE_DAYS: 30, RETENTION_SIZE_CAP_BYTES: 524288000`. `U:tests/0018-contracts.test.mjs:64`.
- `U:tests/prd9-sandbox.test.mjs:654-679` uses `RETENTION_SIZE_CAP_BYTES` as the ctx_batch budget argument, not the cleanup.
