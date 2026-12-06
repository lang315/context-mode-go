# cmgo upstream sync PR 5: subagent stats, doctor checks, hook log cap: design

Date: 2026-12-06. Status: decisions approved by the owner (Q86-Q97, §7). This spec covers PR 5 of the upstream v2 sync:

- `ctx_stats` splits this session's calls by agent: the main session and each subagent type (C10).
- `cmgo doctor` and `ctx_doctor` gain five checks: integrity, index counts, a newer-schema warning, recent hook errors, and a hook round trip (C11).
- `hook-errors.log` is capped at 1 MiB (Q91).

It is stacked on PR 4 (#25). Research: `docs/superpowers/research/2026-12-04-upstream-v2/pr5-facts-upstream.md` (`U:` citations), `pr5-facts-cmgo.md` and `pr5-facts-live.md`.

## 1. Scope

| Item | Source | Decision |
|---|---|---|
| Subagent rows in `ctx_stats` | C10, v2.2.5-2.2.6 (#1437, #1440) | Ported, cmgo format, this session only (Q88, Q92, Q93) |
| Doctor: integrity, index counts, newer schema, hook errors, hook round trip | C11 (D5, D8, D9) | Ported as report-only checks (Q89, Q95-Q97) |
| `hook-errors.log` size cap | none (cmgo) | New (Q91) |
| 500 MB per-project size cap | C12 | Not ported (Q86): chunk text is 3.2 MB across 11 projects; the file's size is the trigram index and `session_events` |
| Replacement shape check | H13 | Not ported (Q87): cmgo's Bash replacement is the hooks docs' own example shape, and v2 has no Bash shape check |
| Doctor auto-heal | C11 (D8 `healLossless`) | Not ported (Q90): doctor reports and names the recovery steps |
| D-1437 index rows for replaced Read/Grep/WebFetch | C10 | Not ported: cmgo replaces no Read/Grep/WebFetch output |
| v2's By-agent table for the project and all time, its Markdown table | C10 | Not ported: the per-call rows live 7 days (§2.5) |

## 2. Subagent stats (C10)

### 2.1 Facts this rests on

- Claude Code 2.1.337 sends `_meta["claudecode/toolUseId"]` on every MCP `tools/call`. It is the same id the PostToolUse hook gets as `tool_use_id` (`pr5-facts-live.md`). It sends no agent id to a user stdio server.
- The hook input carries `agent_id` and `agent_type` when the hook fires inside a subagent (code.claude.com/docs/en/hooks.md). v2 treats `agent_id` alone as the subagent marker and stores `agent_type`, or `subagent` when it is missing (`U:src/core/policy/subagent.ts:47-50`, `U:src/core/contracts/constants.ts:468-469`).
- About 30% of cmgo tool uses in the last 30 days came from subagents: 1,406 of 4,685 occurrences in transcripts. Today they count as main-session calls.

### 2.2 Schema (migration 8)

Append one entry to `migrations` in `internal/store/store.go`:

```sql
CREATE TABLE tool_calls (
  call_id TEXT PRIMARY KEY,
  server_id TEXT NOT NULL,
  cc_pid INTEGER NOT NULL DEFAULT 0,
  started_at TEXT NOT NULL DEFAULT '',
  window TEXT NOT NULL DEFAULT '',
  project TEXT NOT NULL,
  tool TEXT NOT NULL,
  returned INTEGER NOT NULL,
  kept INTEGER NOT NULL,
  at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX tool_calls_window ON tool_calls(window);
CREATE TABLE call_agents (
  call_id TEXT PRIMARY KEY,
  agent_type TEXT NOT NULL,
  at TEXT NOT NULL DEFAULT (datetime('now'))
);
```

The migration only adds tables, so older binaries keep working on a v8 file.

### 2.3 Server side

- Each handler that records stats passes the call id: `req.Params.Meta["claudecode/toolUseId"]` when it is a non-empty string, else `""`. The stats job carries it.
- `AddToolStatExec` keeps its two statements. When the call id is not empty, it adds `INSERT OR IGNORE INTO tool_calls (call_id, server_id, cc_pid, started_at, window, project, tool, returned, kept)` in the same transaction, with the same `cc_pid`, `started_at`, `window`, `returned` and `kept` as the `tool_stats` row.
- `linkLate` (`internal/store/stats.go`), which gives a session's early `tool_stats` rows their window once the session links to its pid, runs the same `UPDATE` on `tool_calls` (`SET window = ? WHERE cc_pid = ? AND project = ? AND window = '' AND started_at >= ?`). The subtraction in §2.5 then compares rows of one window. `OR IGNORE`: a repeated id, such as the retry of an input-request round trip, never counts twice.
- No other path changes. A call with no id (another client, a dropped job) still counts in `tool_stats`, and in the main session line of §2.4.

### 2.4 Hook side

- `install.HookEvents` gets two rows: event `PostToolUse`, arg `posttooluse`, and event `PostToolUseFailure`, arg `posttoolusefailure`, both with matcher `mcp__cmgo__.*`. A ctx_* call that returns `isError` fires PostToolUseFailure (spike §8), and cmgo records stats for error results too. They are separate matcher entries, so the existing pipe list keeps its exact-name meaning. `cmgo install` writes them; `uninstall` removes them with the others.
- In `postToolUse` and `postToolUseFailure`, a tool whose name starts with `routing.ToolPrefix` takes its own branch and returns: no capture events, no compaction.
  - `agent_id` is a non-empty string and `tool_use_id` is a non-empty string: open the store (hook busy timeout) and run `INSERT OR IGNORE INTO call_agents (call_id, agent_type) VALUES (?, ?)`, with `agent_type` when it is a non-empty string, else `subagent`. A busy DB drops the row, as other hook writes do.
  - Otherwise (the main session, an `--agent` session with `agent_type` only): return without opening the store.
- `install.Status` records the PostToolUse and PostToolUseFailure entries by matcher, so doctor (§3.4) can tell the two apart. Doctor counts distinct events, which stays 7.
- The hook does not depend on the server's row: `call_agents` is joined at read time, so the order of the two writes does not matter. The server writes through a queue, so it can land after the hook.

### 2.5 Report

`ctx_stats`, in the "This session" section, after the tool rows, when the session is linked and at least one `tool_calls` row of its window has a `call_agents` row:

```
By agent
  main session             41 calls     1.2 MB kept    80.0 KB returned
  general-purpose           9 calls   300.0 KB kept    12.0 KB returned
```

- Rows use the tool row format: `"  %-22s %4d calls  %9s kept  %9s returned"` with `KB()`. The block starts with a blank line, then `By agent`.
- A subagent row is `SELECT a.agent_type, count(*), sum(c.kept), sum(c.returned) FROM tool_calls c JOIN call_agents a USING (call_id) WHERE c.window = ? GROUP BY a.agent_type`.
- `main session` is the session's totals (the sums of its `tool_stats` rows) minus the sums of the subagent rows. So hook-written `bash-compact` rows and calls with no id count as the main session.
- Order: `main session` first, then subagent types by calls descending, then name ascending. A name longer than 22 characters is cut to 21 characters plus `…`, counted in runes.
- The session headline, the tool rows, the project and lifetime lines and the statusline do not change.
- `ctx_purge` with `scope: "project"` deletes the project's `call_agents` rows (`call_id IN (SELECT call_id FROM tool_calls WHERE project = ?)`) and then its `tool_calls` rows, in the same transaction as its `tool_stats` delete. A session purge leaves them, as it leaves `tool_stats`.
- Retention: `CleanupIfDue` deletes `tool_calls` and `call_agents` rows whose `at` is older than `SessionRetention` (7 days), in the same transaction as the session rule.

## 3. Doctor (C11)

The report keeps its order and adds lines as listed. `cmgo doctor` and `ctx_doctor` print the same report. `<dir>` is the data dir (`$CMGO_DIR`).

### 3.1 Database: newer schema

The Database line reads `user_version` before it opens the store. When it is higher than `len(migrations)`:

`[WARN] Database: <path> schema v<N> is newer than this cmgo (v<M>) — fix: install the newer cmgo again, or restore the backup taken before it`

Otherwise the line is as today. In the newer-schema case the Database check does not call `store.Open`, so it skips the FTS5 probe. The Project keys check still opens the store, which writes nothing there: `migrate` returns early on a newer file.

### 3.2 Integrity (new line after Database)

`PRAGMA integrity_check` on a read-only open (`store.OpenReadOnly`). It takes 1.6 s on the live 122 MB file.

- `[OK] Integrity: ok`
- `[FAIL] Integrity: <reason> — fix: quit every Claude Code session, then move cmgo.db, cmgo.db-wal and cmgo.db-shm in <dir> aside (or restore a copy from <dir>/backups); cmgo creates a new empty database on next start`
- `<reason>` is the first row of the result that is not SQLite's `*** in database main ***` header, or the error that reading the next row returns (on a damaged page that is `sqlite3: database disk image is malformed`).
- If the open fails, the line is skipped (the Database line already fails).

### 3.3 Index (new line after Integrity)

`[OK] Index: this project <n> sources, <m> chunks; all projects <N> sources`

`<n>` and `<m>` count the rows of the current `ProjectKey`. An empty index is `0 sources, 0 chunks` and stays OK.

### 3.4 Hooks: the subagent entry

The Hooks line also requires a PostToolUse and a PostToolUseFailure entry with matcher `mcp__cmgo__.*` and a cmgo command. Missing: `[WARN] Hooks: <events> mcp__cmgo__.* entry missing — fix: cmgo install`, where `<events>` names the missing ones. The OK text keeps its form and counts events (7).

### 3.5 Hook round trip (new line after Hook binary)

Doctor runs the hook binary 3 times as `<hook> pretooluse`. Each run uses its own temp `CMGO_DIR`, removed afterwards, so the real DB is not touched. The other env is inherited. The run feeds this on stdin:

```json
{"session_id":"cmgo-doctor","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls"},"tool_use_id":"cmgo-doctor"}
```

- FAIL when a run exits non-zero, times out (5 s), or prints output that is neither empty nor one valid JSON object: `[FAIL] Hook round trip: <reason> — fix: cmgo install`.
- WARN when the fastest of the 3 runs takes over 50 ms: `[WARN] Hook round trip: fastest of 3 runs took <n> ms (over 50 ms)`.
- Else `[OK] Hook round trip: <n> ms (fastest of 3)`.
- Skipped when the Hook binary line failed.
- With a temp `CMGO_DIR` and no MCP-ready sentinel, `pretooluse` takes the passthrough path and opens no store. The check proves that the binary starts, parses stdin and exits cleanly within the bound. It does not test the DB, which §3.2 does.

### 3.6 Hook errors (new line after Hook round trip)

Doctor reads the last 64 KiB of `<dir>/hook-errors.log`, not `.1`, and drops a first partial line. It counts lines whose RFC 3339 timestamp is within the last 24 h.

- `[OK] Hook errors: none in the last 24 h` (also when the file does not exist).
- `[WARN] Hook errors: <n> in the last 24 h; last: <the newest line, cut to 200 characters> — see <path>`

## 4. Hook log cap (Q91)

`logHookError`, before it opens the log: if `<dir>/hook-errors.log` is over 1 MiB (`1 << 20`), rename it to `hook-errors.log.1`, replacing an older `.1`. Best effort: a failed stat or rename is ignored, as the write is. Two hooks that rotate at once can lose lines, and in the worst case the full log: the second rename moves the first hook's new, small log over `.1`. That takes two hook errors in the same moment; it is accepted for an error log.

## 5. Tests and evidence

- Store: migration 8 on a v7 file keeps every row. `AddToolStatExec` with an id writes one `tool_calls` row, and twice with the same id still one. With no id it writes none. Cleanup drops rows older than 7 days and keeps newer ones.
- Server: a handler call with `_meta["claudecode/toolUseId"]` produces a `tool_calls` row with that id. A call without `_meta` produces none.
- Hook: `mcp__cmgo__ctx_search` with `agent_id`/`agent_type` writes one `call_agents` row, through `posttooluse` and through `posttoolusefailure`. With no `agent_type` the row says `subagent`. Without `agent_id` the DB file is not created (CMGO_DIR in scratch). No capture event is written for these tools.
- Report: a session with main and subagent calls renders the block exactly. With no subagent calls it renders none. Also pinned: the name cut, and the order.
- Doctor: each new line in each state. Integrity uses a corrupted scratch file. The round trip uses a fake hook binary that exits 1, prints junk, or sleeps. Hook errors uses lines inside and outside 24 h and a missing file. The newer schema uses a file with a high `user_version`.
- Log cap: a log over 1 MiB is renamed before the write. The new line lands in a fresh file.
- Install: `HookEvents` has the new row. `cmgo install` writes it, a second install leaves settings as they are, and `uninstall` removes it.
- Evidence: gofmt, vet, `go test`, the `-race` tail, and `bench/hook-latency.py` with two new cases: `posttooluse mcp__cmgo__ main session` (no DB open) and `posttooluse mcp__cmgo__ subagent` (one insert), p95 ≤ 10 ms each.

## 6. Parity and docs

- Golden lists: `KNOWN-DIFFS.md` gets `stats:by-agent` (the `By agent` block of `ctx_stats`; the TS fork has none). `HOOKS-KNOWN-DIFFS.md` gets `posttooluse:subagent-agent` (PostToolUse on `mcp__cmgo__.*` writes a `call_agents` row; the TS fork does not match those tools). Both rows note that no golden case runs such a call, so none is skipped. The doctor lines are cmgo's own (doctor-import spec) and have no golden.
- `CLAUDE.md` (owner's yes needed, applied by the reviewer):
  - Hooks paragraph: PostToolUse on `mcp__cmgo__.*` records the subagent of a ctx_* call.
  - Store paragraph: tables `tool_calls` and `call_agents`.
  - `hook-errors.log` is rotated to `.1` at 1 MiB.
- README: `ctx_stats` shows this session by agent, and doctor has the new checks.
- Skills: `ctx-stats` mentions the By agent block, and `ctx-doctor` the new lines, if their text lists report sections. The plan checks the current text.

## 7. Install

Migration 8 runs at the first store open of the new binary and only adds tables. `cmgo install` must run to add the PostToolUse `mcp__cmgo__.*` entry; until then the doctor Hooks line warns, and there are no subagent rows. Per Q84, PR 5 is installed only after the PR 4 measurement week.

## 8. Spike before the plan

Done on 2026-12-06 (`pr5-spike.md`). The ids are byte-equal, the subagent hook input has `agent_id` and `agent_type`, the `mcp__x__.*` matcher matches, and an `isError` result fires PostToolUseFailure. §2.4 is updated for the last point. The original plan follows.

The id join rests on a bundle scan, and one bundle path remaps tool use ids (`EN`: a per-context map lookup that falls back to the id itself). Before the plan, one real `claude -p` run checks the facts. It needs the owner's OK, and runs in a scratch project with `--setting-sources project` and scratch `--settings`, so the live cmgo hooks stay out. The setup is a scratch stdio MCP server that logs `params._meta` of each `tools/call`, plus scratch PostToolUse and PostToolUseFailure hooks on `mcp__spike__.*` that log their input. The prompt has a subagent call the tool twice, once returning a normal result and once returning `isError: true`. The run records:

1. Whether `_meta["claudecode/toolUseId"]` and the hook's `tool_use_id` are byte-equal.
2. Whether the hook input has `agent_id` and `agent_type` inside the subagent.
3. Whether the matcher `mcp__spike__.*` matches.
4. Which event fires for the `isError` result.

The results go into `pr5-spike.md` and settle §2.4.

## 9. Decisions

- **Q86.** C12 size cap not ported.
- **Q87.** H13 shape check not ported.
- **Q88.** C10 ported: per-call rows by `claudecode/toolUseId`, agent rows from the PostToolUse hook.
- **Q89.** Doctor gains integrity, index counts, newer schema, hook errors, hook round trip.
- **Q90.** No auto-heal; doctor names the recovery steps.
- **Q91.** `hook-errors.log` rotates to `.1` at 1 MiB.
- **Q92.** `tool_calls` and `call_agents` tables, 7-day retention, By agent for this session only.
- **Q93.** By agent block in cmgo's tool row format, main session first.
- **Q98.** Spike run (done, §8). **Q99.** The `CLAUDE.md` edit is approved, applied by the reviewer.
- **Q94.** The hook's `mcp__cmgo__` branch writes only the agent row and opens no DB for a main-session call.
- **Q95.** Integrity line texts, report only.
- **Q96.** Hook round trip: 3 runs in a temp `CMGO_DIR`, FAIL on exit or junk output, WARN over 50 ms.
- **Q97.** Hook errors: last 64 KiB of the current log, 24 h window. Plus the Index line and the newer-schema warning.
