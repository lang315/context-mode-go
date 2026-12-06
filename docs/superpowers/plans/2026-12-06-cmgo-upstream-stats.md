# cmgo upstream sync PR 5: subagent stats, doctor checks, hook log cap Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `ctx_stats` splits this session's calls by agent, `cmgo doctor` gains five report-only checks, and `hook-errors.log` rotates at 1 MiB.

**Architecture:** The MCP server stores one `tool_calls` row per ctx_* call, keyed by `_meta["claudecode/toolUseId"]`. The PostToolUse and PostToolUseFailure hooks on `mcp__cmgo__.*` store the subagent type in `call_agents` under the same id. `ctx_stats` joins the two tables at read time. Doctor adds integrity, index, newer-schema, hook round trip and hook error lines, and never writes the real DB.

**Tech Stack:** Go 1.27, ncruces go-sqlite3 + FTS5, modelcontextprotocol go-sdk v1.8.0, Python 3 for `bench/hook-latency.py`.

**Spec:** `docs/superpowers/specs/2026-12-06-cmgo-upstream-stats-design.md` (§ numbers below), with `docs/superpowers/research/2026-12-04-upstream-v2/pr5-spike.md`.

## Global Constraints

- Branch `upstream-v2-stats`, on PR 4's tip. One commit per task. Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Do not push.
- Migration 8 is one new entry appended to `migrations` in `internal/store/store.go`, with the exact SQL of spec §2.2. Never edit an earlier entry.
- The call id is `req.Params.Meta["claudecode/toolUseId"]` when it is a non-empty string, else `""`.
- The subagent marker is `agent_id` as a non-empty string. The type is `agent_type` when it is a non-empty string, else `subagent`.
- Matcher text: `mcp__cmgo__.*`. Tool prefix: `routing.ToolPrefix` (`mcp__cmgo__`).
- Retention of `tool_calls`/`call_agents`: `store.SessionRetention` (7 days).
- Report row format: `"  %-22s %4d calls  %9s kept  %9s returned"` with `stats.KB`. Block heading `By agent`, label `main session`, name cut at 22 runes to 21 + `…`.
- Doctor texts are verbatim from spec §3. Bounds: round trip 3 runs, 5 s timeout per run, WARN over 50 ms. Hook errors: last 64 KiB, 24 h window, last line cut to 200 characters.
- Log cap `1 << 20` bytes, rotated name `hook-errors.log.1`.
- `cmgo-hook` must not import `mcpserver`, `executor`, `fetch` or `walk`. Check with `go list -deps ./cmd/cmgo-hook`.
- Doctor never opens the real DB for writing beyond today's `checkDatabase` `store.Open`. The round trip uses a temp `CMGO_DIR` per run.
- No `go install`, `cmgo install`, npm or `claude` runs. Hand-run binaries use scratch `CMGO_DIR`, `HOME` and `CLAUDE_CONFIG_DIR`. Never commit `bench/__pycache__`.
- Do not edit `CLAUDE.md`. The reviewer applies it (Q99).

## Decisions this plan takes where the spec is silent

The owner approved all five on 2026-12-06 (Q100-Q104).

1. `StatsRecorder.Record` and `RecordExec` gain a `callID string` parameter right after `tool`. A helper `callID(req *mcp.CallToolRequest) string` in `internal/mcpserver/stats.go` reads it. All 14 call sites pass `callID(req)`.
2. The `main session` row clamps each field (calls, kept, returned) at 0 if the subtraction goes negative. It can only go negative through rows from an old binary.
3. The hook round trip stops at the first failed run and reports that run's reason.
4. Doctor's newer-schema check reads `user_version` through `store.OpenReadOnly` before `checkDatabase` calls `store.Open`. A missing file skips the check. The latest version comes from a new `store.LatestSchema() int` (`len(migrations)`).
5. `doctor.Env` gains `ProjectKey string` (from `cfg.ProjectKey`) for the Index line, and `Now func() time.Time` (nil = `time.Now`) for the Hook errors window.

## Review Focus

1. **A session that links to its pid after its first calls.** Calls recorded before the link have window `''` and get the session's window later. By agent must still count them. Test: Task 1 `TestToolCallsFollowLinkLate`.
2. **Main-session subtraction going negative.** Example: `call_agents` rows whose `tool_stats` counts were made by an old binary that wrote no `tool_calls`. The report must never print a negative number. Test: Task 2 `TestFormatAgentsMainClamp`.
3. **`agent_id` present but not a string (number, null, empty).** It counts as the main session: no row, no DB open. Test: Task 3 `TestCallAgentNotString`.
4. **A hook binary that hangs.** Doctor must finish within one 5 s timeout, not 15 s. Test: Task 4 `TestRoundTripStopsAtFirstFailure`.
5. **A `hook-errors.log` with a garbled or timestamp-less line, or a first partial line in the 64 KiB tail.** These lines are skipped, with no panic and no false count. Test: Task 4 `TestHookErrorsBadLines`.

---

### Task 1: Store: migration 8, call rows, agent rows, cleanup, purge

**Files:**
- Modify: `internal/store/store.go` (`migrations`, `CleanupIfDue`), `internal/store/stats.go` (`AddToolStatExec`, `linkLate`), `internal/store/purge.go` (`PurgeProject`)
- Create: `internal/store/agents.go`
- Test: `internal/store/agents_test.go`

**Interfaces:**
- Produces:
  - `func (s *Store) AddToolStatExec(serverID string, ccPID int, project, startedAt, tool string, returned, kept, unmeasured int64, callID string) error`: `callID` is appended as the last parameter.
  - `func (s *Store) AddCallAgent(callID, agentType string) error`: `INSERT OR IGNORE INTO call_agents (call_id, agent_type) VALUES (?, ?)`.
  - `type AgentStat struct { Type string; Calls, Kept, Returned int64 }`
  - `func (s *Store) SessionAgents(window string) ([]AgentStat, error)`: the spec §2.5 query, ordered by calls DESC, then type ASC.
  - `func LatestSchema() int`: returns `len(migrations)`.

- [ ] **Step 1: Write the failing tests** in `agents_test.go`:
  - `TestMigration8KeepsRows`: a v7 file with rows in `tool_stats` and `sources` opens at v8 with the same rows and empty `tool_calls`/`call_agents`.
  - `TestToolCallsWrite`: `AddToolStatExec(..., "toolu_1")` writes one `tool_calls` row whose `returned`, `kept` and `window` equal the `tool_stats` row's. A second call with `"toolu_1"` leaves one row and still adds to `tool_stats`. `""` writes no `tool_calls` row.
  - `TestToolCallsFollowLinkLate` (Review Focus 1): a call recorded before its session links has `window = ''`. After the link, `SessionAgents(sessionID)` includes it once an agent row exists.
  - `TestSessionAgents`: three calls, two with `call_agents` rows `general-purpose` and one `Explore`. The result is `[{general-purpose 1 …} {Explore 1 …}]` in the stated order, with the kept and returned sums. Another window's rows are excluded.
  - `TestCleanupDropsOldCallRows`: rows with `at` 8 days old are deleted from both tables and 6-day-old rows are kept, by `CleanupIfDue` with the clock 8 days ahead.
  - `TestPurgeProjectDropsCallRows`: `PurgeProject(p)` deletes p's `tool_calls` and their `call_agents` rows, and leaves another project's.

- [ ] **Step 2: Run** `go test ./internal/store -run 'Migration8|ToolCalls|SessionAgents|CleanupDropsOldCallRows|PurgeProjectDropsCallRows' -count=1`. Expected: FAIL (undefined `AddCallAgent`, `SessionAgents`, wrong arity).

- [ ] **Step 3: Implement.**
  - Migration 8 is the spec §2.2 SQL.
  - `AddToolStatExec` adds the `INSERT OR IGNORE INTO tool_calls (...)` of spec §2.3 in its transaction, using the `window` it already computed.
  - `linkLate` runs the spec §2.3 `UPDATE tool_calls` after its `tool_stats` update.
  - `CleanupIfDue` deletes `call_agents` rows whose `call_id` is in `tool_calls` with `at < cutoff`, then those `tool_calls` rows, then `call_agents` rows with `at < cutoff`. The cutoff is `now - SessionRetention`, in `datetime()` form like the session rule, inside the same transaction.
  - `PurgeProject` adds the two deletes of spec §2.5 before its `tool_stats` delete.
  - Fix every existing caller of `AddToolStatExec` to pass `""` for now (Task 2 passes the real id).

- [ ] **Step 4: Run** the Step 2 command, then `go test ./internal/store ./internal/mcpserver ./cmd/... -count=1`. Expected: PASS.

- [ ] **Step 5: Commit** `feat(store): per-call and per-agent rows for ctx_* stats (migration 8)`.

### Task 2: Server call id and the By agent block

**Files:**
- Modify: `internal/mcpserver/stats.go` (`statJob`, `Record`, `RecordExec`, the worker), every handler that calls `Record`/`RecordExec` (`execute.go`, `batch.go`, `index.go`, `search.go`, `resume.go`, `ctxstats.go`, `doctor.go`, `upgrade.go`, and `purge.go` if it records), `internal/store/stats.go` (`StatsSnapshot.Agents`, filled in `Stats`), `internal/stats/report.go` (`Report.Agents`, `Format`), the code that maps `StatsSnapshot` to `stats.Report`
- Test: `internal/mcpserver/stats_test.go`, `internal/stats/report_test.go`

**Interfaces:**
- Consumes: `AddToolStatExec(..., callID)`, `SessionAgents(window)` and `AgentStat` from Task 1.
- Produces:
  - `func callID(req *mcp.CallToolRequest) string`
  - `Record(d *Deps, tool, callID string, raw int64, res *mcp.CallToolResult)`
  - `RecordExec(d *Deps, tool, callID string, raw int64, res *mcp.CallToolResult, unmeasured bool)`
  - `StatsSnapshot.Agents []AgentStat`: filled only when `SessionLinked`.
  - `stats.AgentRow struct { Name string; Calls, Kept, Returned int64 }` and `stats.Report.Agents []AgentRow`: subagent rows only. `Format` computes `main session`.

- [ ] **Step 1: Write the failing tests:**
  - `TestRecordCallID` (mcpserver): the id must travel through JSON-RPC decode, not a hand-built struct. Use a client `CallTool` over the SDK's in-memory transport, or a raw `tools/call` line in the `cmd/cmgo` serve test, with the spike's shape: `"_meta":{"claudecode/toolUseId":"toolu_9","progressToken":2}`. After `Flush`, there is a `tool_calls` row `toolu_9`. A call with no `_meta`, or with a non-string value, has none.
  - `TestFormatAgents` (stats): Tools sum to 50 calls, 1.5 MB kept and 95 KB returned. Agents are `general-purpose` (9 calls, 300 KB kept, 12 KB returned) and `Explore` (2 calls, 20 KB, 3 KB). The output contains exactly this block, after the tool rows:
    ```
    \nBy agent\n  main session             39 calls  <KB(1.5MB-320KB)> kept  <KB(80KB)> returned\n  general-purpose           9 calls ...\n  Explore                   2 calls ...\n
    ```
    Build the expected lines with the same `fmt.Sprintf` format and `KB()` values, so widths are pinned by the format string.
  - `TestFormatAgentsNone`: no Agents means no `By agent` text.
  - `TestFormatAgentsMainClamp` (Review Focus 2): agents sum to more calls and bytes than Tools. The main session row prints `0 calls` and `KB(0)`.
  - `TestFormatAgentsNameCut`: a 30-rune type prints its first 21 runes plus `…`.
  - `TestFormatAgentsOrder`: types with equal calls sort by name.

- [ ] **Step 2: Run** `go test ./internal/mcpserver -run TestRecordCallID -count=1` and `go test ./internal/stats -run TestFormatAgents -count=1`. Expected: FAIL.

- [ ] **Step 3: Implement.**
  - The job carries `callID`, and the worker passes it to `AddToolStatExec`.
  - `Stats` calls `SessionAgents(<linked session id>)` when linked; the session id is the window.
  - `Format` prints the block after the tool rows and before `Session memory`, only when `len(r.Agents) > 0`.
  - Sort Agents in `Format` by calls DESC, then name, so the store's order is not relied on.

- [ ] **Step 4: Run** `go test ./internal/mcpserver ./internal/stats ./internal/store -count=1`, including `TestGoldenV2` and the stats goldens. Expected: PASS, no golden change.

- [ ] **Step 5: Commit** `feat(stats): ctx_stats shows this session by agent`.

**Checkpoint A** (after Task 2): report the diff stat, the test output, and the rendered `By agent` block from `TestFormatAgents`.

### Task 3: Hook branch and install entries

**Files:**
- Create: `internal/hookcmd/callagent.go`
- Modify: `internal/hookcmd/hookcmd.go` (`postToolUse`, `postToolUseFailure`), `internal/install/hooks.go` (`HookEvents`), `internal/install/status.go` (`Status`, `Inspect`, `ownBinary`)
- Test: `internal/hookcmd/callagent_test.go`, `internal/install/hooks_test.go` (or the existing install test file)

**Interfaces:**
- Consumes: `AddCallAgent(callID, agentType)` from Task 1.
- Produces:
  - `func recordCallAgent(h *hookCtx, tool string) (handled bool, err error)`: `handled` is true for any tool with `routing.ToolPrefix`.
  - `HookEvents` gains two rows: `{"PostToolUse", "posttooluse", "mcp__cmgo__.*"}` and `{"PostToolUseFailure", "posttoolusefailure", "mcp__cmgo__.*"}`.
  - `install.Status.Events` lists each event once.
  - New `install.Status.CallAgentEvents []string`: the events that have a cmgo command under matcher `mcp__cmgo__.*`.

- [ ] **Step 1: Write the failing tests:**
  - `TestCallAgentRow`: `posttooluse` with `tool_name: "mcp__cmgo__ctx_search"`, `tool_use_id: "toolu_1"`, `agent_id: "a1"`, `agent_type: "Explore"` writes `call_agents` `(toolu_1, Explore)`. The same through `posttoolusefailure`. No `session_events` row is written for either.
  - `TestCallAgentNoType`: no `agent_type` gives `subagent`.
  - `TestCallAgentMainSession`: no `agent_id` prints nothing, exits 0, and `$CMGO_DIR/cmgo.db` does not exist afterwards (fresh scratch dir).
  - `TestCallAgentNotString` (Review Focus 3): `agent_id` as `7`, `null` or `""` behaves like the main session.
  - `TestCallAgentNoToolUseID`: `agent_id` set, `tool_use_id` missing: no row, no DB.
  - `TestInstallCallAgentEntries`: after `cmgo install` into scratch settings:
    - PostToolUse and PostToolUseFailure each have an entry with matcher `mcp__cmgo__.*` running `<hook> posttooluse` / `posttoolusefailure`.
    - A second install leaves the file byte-equal.
    - `uninstall` removes both entries and leaves no cmgo command.
    - `Inspect` reports `Events` with 7 distinct names and `CallAgentEvents == ["PostToolUse", "PostToolUseFailure"]`.

- [ ] **Step 2: Run** `go test ./internal/hookcmd -run CallAgent -count=1` and `go test ./internal/install -count=1`. Expected: FAIL.

- [ ] **Step 3: Implement.**
  - `postToolUse` and `postToolUseFailure` call `recordCallAgent` first and return its error when `handled`.
  - The DB is opened only when both ids are non-empty strings.
  - `ownBinary` takes the matcher into account, so a cmgo command under the pipe-list matcher and one under `mcp__cmgo__.*` are told apart.
  - `Events` stays one entry per event for the doctor count.

- [ ] **Step 4: Run** `go test ./internal/hookcmd ./internal/install ./internal/doctor ./cmd/... -count=1` and `go list -deps ./cmd/cmgo-hook | grep -E 'mcpserver|executor|fetch|walk'` (expect no output). Expected: PASS. Doctor's existing Hooks tests still say `7/7`.

- [ ] **Step 5: Commit** `feat(hookcmd): record the subagent of a ctx_* call`.

### Task 4: Doctor checks

**Files:**
- Modify: `internal/doctor/report.go` (line order), `internal/doctor/checks.go` (`checkDatabase`), `internal/doctor/settings.go` (`checkHooks`), `internal/doctor/env.go` (`Env.ProjectKey`, `Env.Now`, `NewEnv`)
- Create: `internal/doctor/health.go` (`checkIntegrity`, `checkIndex`), `internal/doctor/roundtrip.go` (`checkHookRoundTrip`), `internal/doctor/hookerrors.go` (`checkHookErrors`)
- Modify: `internal/store/health.go` (add `IntegrityCheck`, `IndexCounts`)
- Test: `internal/doctor/health_test.go`, `roundtrip_test.go`, `hookerrors_test.go`, existing `report_test.go`

**Interfaces:**
- Consumes: `store.LatestSchema()` from Task 1, and `install.Status.CallAgentEvents` from Task 3.
- Produces:
  - `func (s *Store) IntegrityCheck() (string, error)`: the first row of `PRAGMA integrity_check`.
  - `func (s *Store) IndexCounts(project string) (sources, chunks, allSources int, err error)`
  - `checkIntegrity(dbPath string) string`: returns `""` to skip the line.
  - `checkIndex(dbPath, project string) string`
  - `checkHookRoundTrip(ctx context.Context, hookBin string) string`
  - `checkHookErrors(dataDir string, now time.Time) string`
- New line order in `Report`: Version, Storage, Database, Integrity, Index, Project keys, Executor, Runtimes, Hooks, Hook binary, Hook round trip, Hook errors, MCP server, Skills, then Statusline and TS plugin as today. Skipped lines (`""`) are dropped before joining.

- [ ] **Step 1: Write the failing tests** (texts verbatim from spec §3):
  - `TestDatabaseNewerSchema`: a file with `PRAGMA user_version = LatestSchema()+1` gives `[WARN] Database: <path> schema v<N> is newer than this cmgo (v<M>) — fix: install the newer cmgo again, or restore the backup taken before it`.
  - `TestIntegrity`: a fresh DB gives `[OK] Integrity: ok`. A corrupted copy gives a line starting `[FAIL] Integrity: ` and ending with the spec's fix text, where `<dir>` is the DB's dir. Pick a corruption that still opens read-only, for example garbling an index page found through `dbstat`, so that `integrity_check` reports it. Assert the FAIL line itself; a skipped line fails the test.
  - `TestIndex`: 2 sources and 5 chunks in project p, plus 1 source in project q, give `[OK] Index: this project 2 sources, 5 chunks; all projects 3 sources`. An empty DB gives `this project 0 sources, 0 chunks; all projects 0 sources`.
  - Existing doctor fixtures that hold only the 7 old entries gain the two `mcp__cmgo__.*` entries in this task, so their expected lines stay OK. Do not weaken the new check to keep old tests green.
  - `TestHooksCallAgentMissing`: settings with today's 7 entries and no `mcp__cmgo__.*` entries give `[WARN] Hooks: PostToolUse, PostToolUseFailure mcp__cmgo__.* entry missing — fix: cmgo install`.
  - `TestRoundTrip`, using fake hook scripts written to `t.TempDir()`:
    - `exit 0`, no output: `[OK] Hook round trip: <n> ms (fastest of 3)`.
    - Prints `{}`: OK.
    - `exit 1`: `[FAIL] Hook round trip: exit status 1 — fix: cmgo install`.
    - Prints `junk`: FAIL whose reason names the output as not JSON.
    - `sleep 0.06`: `[WARN] Hook round trip: fastest of 3 runs took <n> ms (over 50 ms)`.
    - Each run's `CMGO_DIR` is a temp dir that no longer exists afterwards. The script writes `$CMGO_DIR` to a file to prove it.
  - `TestPreToolUseNoStore` (in `internal/hookcmd`): the spec §3.5 fixture, run through `pretooluse` with an empty scratch `CMGO_DIR`, exits 0 and leaves no `cmgo.db`. If it does create one, stop and report: the round trip would pay migrations on each run.
  - `TestRoundTripStopsAtFirstFailure` (Review Focus 4): a script that sleeps 10 s gives FAIL with a timeout reason. The check returns in under 6 s. Use a 5 s timeout constant that the test can lower through a package var.
  - `TestHookErrors`, with `now` fixed:
    - Missing file: `[OK] Hook errors: none in the last 24 h`.
    - Two lines inside 24 h and one older: `[WARN] Hook errors: 2 in the last 24 h; last: <newest line> — see <path>`.
    - A 300-character line is cut to 200 characters.
  - `TestHookErrorsBadLines` (Review Focus 5): a 70 KiB file whose tail starts mid-line, with a line without a timestamp and a line of invalid UTF-8. Only well-formed lines inside 24 h count, and there is no panic.

- [ ] **Step 2: Run** `go test ./internal/doctor ./internal/store -count=1`. Expected: FAIL.

- [ ] **Step 3: Implement.**
  - Integrity and Index open the DB with `store.OpenReadOnly`.
  - The round trip runs `exec.CommandContext(<hook>, "pretooluse")` with the spec §3.5 stdin, the inherited env plus `CMGO_DIR=<temp>`, and `time.Since` around `Run`. The fastest duration is in whole ms.
  - Hook errors reads with `Seek(-65536, io.SeekEnd)`, clamped at 0. When the seek is not at 0 it drops the first line. It parses the first space-separated field with `time.RFC3339`.
  - `NewEnv` sets `ProjectKey` from `cfg.ProjectKey`.

- [ ] **Step 4: Run** `go test ./internal/doctor ./internal/store ./internal/mcpserver ./cmd/... -count=1`. Expected: PASS. Then build `bin/` and run `bin/cmgo doctor` with scratch `CMGO_DIR`, `HOME` and `CLAUDE_CONFIG_DIR`. Paste its output in the checkpoint. It must show `[OK] Hook round trip`, using the real `bin/cmgo-hook`.

- [ ] **Step 5: Commit** `feat(doctor): integrity, index, newer schema, hook round trip and hook error checks`.

**Checkpoint B** (after Task 4): diff stat, test output, the scratch `cmgo doctor` output.

### Task 5: Hook log cap

**Files:**
- Modify: `internal/hookcmd/hookcmd.go` (`logHookError`)
- Test: `internal/hookcmd/hookcmd_test.go`

- [ ] **Step 1: Write the failing test** `TestHookLogRotates`: `$CMGO_DIR/hook-errors.log` holds `1<<20 + 1` bytes and an old `hook-errors.log.1` exists. After one logged error, `.1` holds the old big file (its size is `1<<20 + 1`), and `hook-errors.log` holds only the new line. A log of exactly `1<<20` bytes is not rotated.
- [ ] **Step 2: Run** `go test ./internal/hookcmd -run TestHookLogRotates -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** in `logHookError` before the open: `os.Stat`, and if `Size() > 1<<20`, `os.Rename(path, path+".1")`. Ignore errors. Use a const `hookLogMax = 1 << 20`.
- [ ] **Step 4: Run** `go test ./internal/hookcmd -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(hookcmd): rotate hook-errors.log at 1 MiB`.

### Task 6: Bench, known diffs, docs, evidence

**Files:**
- Modify: `bench/hook-latency.py`, `testdata/golden/KNOWN-DIFFS.md`, `testdata/golden/HOOKS-KNOWN-DIFFS.md`, `README.md`, `internal/install/skills/ctx-stats/SKILL.md` and `internal/install/skills/ctx-doctor/SKILL.md` (only if they list report sections), the test that checks known-diff ids (`internal/hookcmd/compact_test.go:219` pattern)
- Do not modify: `CLAUDE.md`

- [ ] **Step 1: Bench cases.** Add to the `cases` list:
  - `posttooluse mcp__cmgo__ main session`: payload `tool_name: "mcp__cmgo__ctx_search"`, `tool_use_id` per run, no `agent_id`. Expect empty output.
  - `posttooluse mcp__cmgo__ subagent`: the same plus `agent_id: "bench"`, `agent_type: "Explore"`. Expect empty output.

  Both use the default 10 ms p95 limit. A binary that predates the branch must not fail the script: it prints nothing for these payloads either.
- [ ] **Step 2: Known diffs.**
  - `KNOWN-DIFFS.md` gets `stats:by-agent`. `HOOKS-KNOWN-DIFFS.md` gets `posttooluse:subagent-agent`. Wording is per spec §6, ending with the spec path.
  - Add both ids to a test that fails if a row is missing, as `compact_test.go:219` does.
- [ ] **Step 3: README and skills.**
  - README: the `ctx_stats` row or paragraph mentions "this session by agent (main session and each subagent type)". The doctor paragraph lists integrity, index counts, newer-schema warning, hook round trip and recent hook errors.
  - Skills: add a sentence only where the current text lists report sections. `go test ./internal/install -count=1`.
- [ ] **Step 4: Evidence.** Run each of these:
  - `gofmt -l .` (expect nothing)
  - `go vet ./...`
  - `go test ./... -count=1`
  - `go test -race ./... -count=1` (tail plus `grep -c "DATA RACE"`)
  - `go list -deps ./cmd/cmgo-hook | grep -E 'mcpserver|executor|fetch|walk'` (expect nothing)
  - `go build -o bin/ ./cmd/cmgo ./cmd/cmgo-hook && python3 -I bench/hook-latency.py bin/cmgo-hook` (with the load average; scratch env as the script sets it)
  - `grep -rn -e 'Record(d, "' internal/mcpserver | grep -v callID` (expect nothing)
- [ ] **Step 5: Commit** `docs: by-agent stats, doctor checks, hook log cap; bench cases`. In the checkpoint report, send the exact `CLAUDE.md` text you would write for spec §6. Use the code as built.

**Checkpoint C** (after Task 6): full evidence and the proposed `CLAUDE.md` text.
