# PR 5 facts: cmgo stats, doctor, cleanup, live data (2026-12-06, branch upstream-v2-stats)

Facts only. Citations are `path:line`.

## 1. Stats today

### Schemas (migrations slice, internal/store/store.go:46)
- `tool_stats` (store.go:90-101): `server_id TEXT, cc_pid INTEGER, project TEXT, tool TEXT, calls INTEGER, bytes_returned INTEGER, bytes_kept INTEGER, started_at TEXT, window TEXT DEFAULT '', updated_at TEXT`, PRIMARY KEY (server_id, tool, window). Indexes `tool_stats_window(window)`, `tool_stats_project(project)` (store.go:103-104). Migration 4 adds `unmeasured_calls INTEGER NOT NULL DEFAULT 0` (store.go:119).
- `stats_totals` (store.go:105-110): `project TEXT PRIMARY KEY, calls, bytes_returned, bytes_kept, first_at TEXT`. One row per project, running lifetime sums.
- Migration 5 caps `bytes_kept` at calls*30000 on old rows (store.go:121-125). Migration 6 renames old tool rows to v2 names (store.go:129-139). Migration 7 (store.go:141-163) rebuilds `sources` (adds `worktree`, `session_id`, AUTOINCREMENT) and adds `source_text`. Seven entries in total.
- There is no per-call or per-agent column; rows are aggregated per (server_id, tool, window).

### How a ctx_* call is recorded
- Each handler defers `d.Stats.Record(d, "<tool>", raw, res)` or, for ctx_execute, `RecordExec(..., unmeasured)`: execute.go:67, batch.go:46, index.go:49, search.go:54, resume.go:34, ctxstats.go:31/36, doctor.go:29/38, upgrade.go:30/34.
- `Record` is `RecordExec(..., false)` (internal/mcpserver/stats.go:72-74). It skips when the recorder is nil, `res` is nil or `res.InputRequests != nil` (stats.go:79-81).
- `returned` = sum of `len(tc.Text)` (UTF-8 bytes) over the result's TextContent items (stats.go:82-87). `kept` = `min(max(0, raw-returned), MaxKeptPerCall)`; `MaxKeptPerCall = 30000` (stats.go:63, 88). `raw` is what the tool produced or read, passed by the handler (0 for search/stats/doctor/upgrade/resume).
- The job holds project = `d.Cfg.ProjectKey` and tool name (stats.go:88). A 256-slot queue with one worker; a full queue drops the job (stats.go:17-19, 98-103). Worker calls `AddToolStatExec(ServerID, CCPID, project, StartedAt, tool, returned, kept, unmeasured)` (stats.go:53).
- `AddToolStatExec` (internal/store/stats.go:33-62): in one tx, UPSERT on (server_id, tool, window) adding 1 call and the bytes; window = newest session linked to `cc_pid` in the project (`newestSession`, stats.go:63-65 region), '' if cc_pid is 0 or none. Second statement UPSERTs `stats_totals` (calls+1, bytes). The key never contains an agent id or a tool_use_id.
- `rawTools` (raw-size tools): ctx_execute, ctx_batch, ctx_index, BashCompactTool (store/stats.go:170-172). `rawBytes` = kept+returned of those tools (store/stats.go:188-196).

### ctx_stats rendering (internal/stats/report.go:57-104)
Per-tool line, sorted by calls desc then name (report.go:70-79):
```
fmt.Fprintf(&b, "  %-22s %4d calls  %9s kept  %9s returned", t.Tool, t.Calls, KB(t.Kept), KB(t.Returned))
if t.Unmeasured > 0 { fmt.Fprintf(&b, "  ·  %d not measured", t.Unmeasured) }
```
Surrounding lines: `"cmgo stats\n\n"`, `"This session  ·  %s  ·  %d calls\n"` (or `"This session  ·  no hook data yet (is cmgo-hook installed?)\n"`), `"  Kept out of context    %s   (%d%% of %s processed)\n"`, `"  Returned to context    %s\n"`, `"  Redirected by hooks    %d calls  ·  ~%s (estimated)\n"` (linked only), then after the tool rows `"\nSession memory  ·  %d events  ·  %d compactions\n"` with category rows `"  %-22s %5d\n"`, `"\nThis project  ·  %d sources indexed (%s)  ·  %d sessions  ·  %d events\n"`, `"\nAll projects  ·  %s kept out"` (+ `"  ·  %d ctx_execute %s not measured"`, `"  ·  %d sessions"`, `"  ·  since YYYY-MM-DD"`), last line `"cmgo " + Version`.
- Data: `Store.Stats` (store/stats.go:208-254). Session linked: tool rows where `window = sessionID`; else rows where `server_id = ?` (stats.go:222-227). Project line counts sources, `sum(length(CAST(content AS BLOB)))` of chunks, sessions, events for the project; lifetime = `SUM(bytes_kept)` over `stats_totals`, `count(*)` of session_meta, `MIN(first_at)`, `SUM(unmeasured_calls)` (stats.go:240-253).

### Statusline (internal/hookcmd/statusline.go; internal/stats/statusline.go)
- Reads stdin JSON `session_id` (else env `CLAUDE_SESSION_ID`), opens the DB read-only, requires `user_version >= 3`, calls `SessionLine(sid)` (statusline.go:27-57). `SessionLine` (store/readonly.go:52-77): per-tool `SUM(bytes_returned), SUM(bytes_kept)` for `window = sid`; sessionKept = sum of kept; sessionRaw = `rawBytes`; lifetime = `SUM(bytes_kept)` of `stats_totals`.
- Output (stats/statusline.go:14-21): `"cmgo  ●  ready"` when not OK; `"cmgo  ●  " + KB(lifetime) + " kept out lifetime"` when session kept is 0; else `"cmgo  ●  <kept> this chat  ·  <lifetime> lifetime  ·  <pct>% kept out"`.

### Request `_meta` in MCP handlers
- SDK: `github.com/modelcontextprotocol/go-sdk v1.8.0` (go.mod:7). Tool handler signature used: `func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error)` (e.g. execute.go:63, ctxstats.go:28), registered with `s.AddTool(&mcp.Tool{...}, handler)` (low-level, raw JSON args).
- `req.Params` is `*mcp.CallToolParamsRaw`, which embeds `Meta \`json:"_meta,omitempty"\`` (go-sdk@v1.8.0/mcp/protocol.go:241-244), with `type Meta map[string]any` (shared.go:504). So `req.Params.Meta` / `req.Params.GetMeta()` is reachable in each handler. Existing code reads `req.Params.InputResponses` and `RequestState` (roots.go:132-133) but no code under internal/ reads `_meta` (grep `_meta|Meta` in internal/mcpserver non-test: no hits).

### agent_id / agent_type
Grep over internal/: only internal/hookcmd/hookcmd.go:205 (`subagent := notNull(h.in, "agent_id") || notNull(h.in, "agent_type")`, pretooluse) and :248 (same test in posttooluse, skips non-Bash or subagent calls for Bash compaction), plus tests (compact_test.go:118, hookcmd_test.go:131, 559-576). Null counts as main session (hookcmd_test.go:559-576). Nothing stores the values. Nothing in internal/mcpserver or internal/store references them.

## 2. Doctor today (internal/doctor)

`Report` (report.go:13-40) prints header `cmgo doctor`, blank line, then lines in this order; `failed` = text contains `"\n[FAIL] "`. Statusline and TS plugin lines only when settings.json was readable.

1. Version (settings.go:19-41): OK `[OK] Version: cmgo %s (hook binary %s)`; WARN `[WARN] Version: cmgo %s (hook binary version unknown: %v) — fix: cmgo upgrade` (error or `timed out after %v`, default timeout 2 s; or `no output`); WARN `[WARN] Version: cmgo %s (hook binary %s differs) — fix: cmgo upgrade`. Runs `<hookbin> version`, last word of output (settings.go:44-57).
2. Storage (checks.go:16-34): `[OK] Storage: %s (writable)` / `[FAIL] Storage: %s — %v` (mkdir + temp file probe).
3. Database (checks.go:38-52): `[OK] Database: %s schema v%d, FTS5 PASS` / `[FAIL] Database: <err>`. Opens via `store.Open` (so applies migrations).
4. Project keys (remap.go:37-49): `[OK] Project keys` / `[WARN] Project keys: %d key(s) from older versions. Fix: run cmgo install` / `[FAIL] Project keys: <err>`.
5. Executor (checks.go:56-72): `[OK] Executor: PASS (shell)` / `[FAIL] Executor: FAIL — <err>` / `[FAIL] Executor: FAIL — exit %d%s` (stderr first 200 JS chars in parens). Runs `echo ok`, timeout 5 s default.
6. Runtimes (checks.go:75-81): `[OK] Runtimes: %d/%d — <names>`.
7. Hooks (settings.go:60-77): `[FAIL] Hooks: could not read %s — %v`; `[WARN] Hooks: missing <events> — fix: cmgo install`; `[OK] Hooks: %d/%d events registered in %s`. Check = every `install.HookEvents` event (7: PreToolUse, PostToolUse, PostToolUseFailure, UserPromptSubmit, SessionStart, Stop, PreCompact; install/hooks.go:14-22) appears in `install.Inspect(settings).Events`, i.e. has a cmgo command. It does not run a hook or read hook-errors.log.
8. Hook binary (settings.go:88-93): `[OK] Hook binary: <path>` / `[FAIL] Hook binary: not found at <path> — fix: cmgo install` (os.Stat, not a dir). Path = binary from settings, else `cmgo-hook` next to cmgo (settings.go:80-86).
9. MCP server (settings.go:96-105): `[WARN] MCP server: not registered — fix: cmgo install`; `[OK] MCP server: registered (<cmd> serve)`; `[WARN] MCP server: registered at <cmd> — fix: cmgo install`.
10. Skills (settings.go:110-132): `[OK] Skills: %d/%d in <dir>`; `[WARN] Skills: could not read <dir> — <err>`; `[WARN] Skills: n/total in <dir>; missing ...; outdated ...; not cmgo's or edited (left as is): ...` plus ` — fix: cmgo install` when missing or outdated.
11. Statusline (settings.go:134-143): `[OK] Statusline: cmgo`, `[OK] Statusline: not set`, `[WARN] Statusline: another command is set (<cmd>)`.
12. TS plugin (settings.go:146-152): `[OK] TS plugin: not enabled`; per enabled plugin `[WARN] TS plugin: <key> is enabled — both inject routing text; fix: cmgo install --disable-ts-plugin`.

No check reads hook-errors.log, DB size, or source counts.

### hook-errors.log writer (internal/hookcmd/hookcmd.go)
- Only writer: `logHookError` (hookcmd.go:149-166), called from `Run` for an error return or a recovered panic (hookcmd.go:89, 93). Path `<cfg.DataDir>/hook-errors.log` (DataDir = `$CMGO_DIR`, default `~/.claude/cmgo`), opened `O_APPEND|O_CREATE|O_WRONLY`, mode 0644, best effort (all failures ignored).
- Line format: `fmt.Fprintf(f, "%s pid=%d %s: %v\n", time.Now().Format(time.RFC3339), os.Getpid(), event, err)`; panics are `panic: %v`.
- No size cap, no rotation, no truncation anywhere (grep `hook-errors` in internal/ and cmd/: only hookcmd.go and tests).

## 3. Cleanup today

`Store.CleanupIfDue(now, retention, every)` (store/store.go:318-369). Sole caller: cmd/cmgo/serve.go:72, at serve start, error non-fatal. Constants: `sourceRetention = 14*24h`, `cleanupEvery = 24h` (serve.go:25-26).
- Gate: `meta.last_cleanup` (RFC3339) missing, unparsable, or older than `every` (store.go:304-316). Not due: read-only, no write lock. Re-checked inside the write tx.
- Source rule: delete sources where `datetime(indexed_at) < now-14d` (all projects), or `label LIKE 'bash:%'` and `indexed_at < now-BashSourceRetention` (48h, bashcompact.go:11). Deletes `chunks` and `chunks_trigram` rows by source_id first, then `sources`; the trigger `sources_text_ad` drops `source_text` rows (store.go:159-161). Returns count of sources deleted.
- Session rule: `session_events` and `session_meta` of sessions whose `last_event_at < now-SessionRetention` (7 days, events.go:34).
- Then writes `last_cleanup`. No rule touches `tool_stats`, `stats_totals`, `vocabulary`, or hook-errors.log. No size-based rule.
- `sources` columns (store.go:141-150): id, project, worktree, session_id, label, chunk_count, code_chunk_count, indexed_at. No accessed/last_used column; age is `indexed_at` only (set at insert; the INSERT writes `COALESCE(NULLIF(?, ''), datetime('now'))`, index.go:164).

## 4. Live data (backup copy only)

Source: `/Users/lang/.claude/cmgo/backups/cmgo-20261206-pre-v2.db` (copied to a scratch dir, queried there, scratch deleted). The live cmgo.db was not opened.
- Backup file 122,224,640 bytes (29,840 pages x 4096; -wal was 0 bytes). `user_version` = 5, so it has no `worktree`, `session_id` or `source_text` (migration 7 not applied): per-project values below use `project` only and there is no raw-text table. `PRAGMA integrity_check` = ok.
- Largest objects (dbstat, bytes): chunks_trigram_data 64,536,576; session_events 23,298,048; chunks_data 10,641,408; chunks_trigram_content 3,985,408; chunks_content 3,985,408; vocabulary autoindex 2,105,344.
- Sources: 152 rows, 11 distinct projects, 2,395 chunks (sum chunk_count). Chunk text: 3,197,287 bytes in `chunks`; `chunks_trigram` holds the same 3,197,287 bytes. 64 sources have label `bash:%`.
- Top 5 projects by chunk bytes (sources, bytes): project #1: 50, 1,233,015; project #2: 44, 925,824; project #3: 19, 492,638; project #4: 10, 172,258; project #5: 3, 107,489. One of the 11 keys is a `.claude/worktrees/...` path under another project's dir (project #4).
- Age of sources by `indexed_at` (backup taken 2026-12-06): <1 d 43; 1-3 d 53; 3-7 d 17; 7-14 d 37; >=14 d 2. Min `2026-11-21 05:50:56`, max `2026-12-06 05:44:20`.
- `session_events`: 20,127 rows; `session_meta` 180 rows. Top 5 projects by event count (own ranking, labels not tied to the source ranking above): #1 6,521; #2 3,066; #3 2,652; #4 1,505; #5 1,283.
- `tool_stats`: 731 rows. `stats_totals`: 181 rows.
- `/Users/lang/.claude/cmgo/hook-errors.log`: does not exist (stat: No such file or directory).
