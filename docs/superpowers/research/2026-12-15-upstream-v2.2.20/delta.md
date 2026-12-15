# Upstream delta v2.2.7 -> v2.2.20 (facts only)

Source: upstream clone `upstream/context-mode`, `git log v2.2.7..v2.2.20` (139 commits: 50 fix, 49 test, 16 docs, 13 chore(release), 9 data, 2 wip), `git diff v2.2.7..v2.2.20 --stat` (131 files; `src/` 58 files, +1717/-389). No CHANGELOG file exists in the clone. No code was run; all facts are from `git log`, `git diff`, `git show`.

Conventions: `U:<path>:<line>` is a line in v2.2.20 (`git show v2.2.20:<path>`). cmgo refs are `C:<path>`. Version = first tag containing the commit. Release commits: v2.2.8 e5aa011b, v2.2.9 eddad0d4, v2.2.10 014e97e5, v2.2.11 e59f2f8a, v2.2.12 5c27a9d7, v2.2.13 22d3ad0e, v2.2.14 b389b89a, v2.2.15 2b7a0e41, v2.2.16 6e99fe8c, v2.2.17 32e8e36b, v2.2.18 227719f8, v2.2.19 6fa3e43f, v2.2.20 f9dbfa14. Most fixes are a `test: red ...` commit followed by a `fix:` commit; only the fix hash is cited.

## 0. Findings that frame the rest

- Not touched between v2.2.7 and v2.2.20 (empty `git diff --stat`): `src/prompt/` (every tool description), `src/core/store/snippet.ts`, `src/core/store/words.ts`, `src/core/index/chunk.ts`, `select.ts`, `shape.ts`, `src/core/compaction/score.ts`. So v2 tool descriptions, snippets, chunking, term parsing and block scoring are the same as in the v2.2.7 goldens.
- `ftsQuery` ranking (RRF, tier sort, typo correction) has no change. The only diffs in `src/core/store/fts.ts` are: a `sourceIds` filter (items T1, T2), a `bet` field on `reserveSource` (lost-bet, skip), and a rewrite of `queryUnits` (recall units, skip).
- `src/core/compaction/{candidates,render}.ts` change only by the type `JournalRow` -> `StateRow` (D-1457-LEAN-READ-2). `readStateRows` is documented as giving "the same block as over readSessionEvents rows" (U:core/journal/read.ts:32 comment). So `testdata/golden/v2-state.json` should not change.
- Upstream schema versions 10 and 11 are events-table indexes (U:core/store/schema.ts:171,178). They are unrelated to cmgo's own migration 10 (chunks tokenizer, `chunks_vocab`).
- cmgo already decided not to port (memory `upstream-v2-sync.md`, line 18): H1 replace-all-tools-over-4KB, H4 UserPromptSubmit recall, H8 subagent protocol, H11 fail-closed hooks, C15, C17; and (PR 6 round 1) lost bet and the v2 chunker. This matters because roughly half of the "hook" commits in this range (#1454, #1466, #1474, #1480, #1504, #1507, #1471 in part) change code that exists only inside those unported features.
- Whole range is dominated by other platforms: Windows, OpenCode 1.19/2.x, Pi/OMP, Codex, Gemini, Qwen, Zed, Bun, in-process hosts, setup engine, `README`.

## 1. Tool surface (Claude Code, macOS)

| ID | Ver | Commit | Change | Refs (v2.2.20) | Relevance |
|---|---|---|---|---|---|
| T1 | 2.2.15 | 1748dcba (#1489) | A handle `source` (e.g. `"s1"`) now scopes the ranked `ctx_search` to that one source id. Before, it resolved to the label and returned every source with that label. A label still returns all sources with it. | U:core/tools/search.ts:118 `handleIds`; U:core/store/fts.ts `sourceIds` param of `ftsQuery`; passed from `page()` and `relevance()` | port, M |
| T2 | 2.2.17 | a3e28011 (#1493) | Same handle scoping for `ctx_purge` (deletes that one source row and its chunks), the JSON-rows path, timeline and the position listing (`ftsListSource`). | U:core/tools/purge.ts:55-58; U:core/tools/search.ts:188 (`AND (:id IS NULL OR id = :id)`); U:core/store/fts.ts:424,547 (`:ids` / `json_each`) | port, M (with T1) |
| T3 | 2.2.17 | 47e1a623 (#1491) | Claude Code 2.1.337+ may put the session scratchpad at `<tmp>/claude-<uid>/s/<12 digits>/scratchpad`. `ctx_execute(file=)` and `ctx_index` now also look there. The digits are `sha256(lowercase(session id))`, first 8 bytes as uint64 big-endian, mod 10^12, zero-padded to 12. The long `<slug>/<session id>/scratchpad` form is tried first. Every step must be a real dir (not a link) owned by this uid. | U:entries/server.ts:166-209 (`scratchpadOf`, `shortScratchpadId`) | port, S. cmgo: `scratchpadDir` handles only the long form (C:internal/mcpserver/roots.go:77-98). Changes a function in open PR #24. |
| T4 | 2.2.8 | 6383249b (#1462) | `safeFetch` refuses a redirect from https to a non-https hop (`ERR_REDIRECT_DOWNGRADE`, reply `Fetch failed: <code>. Fix: check the URL or proxy.`, U:core/contracts/errors.ts:19). Used by `ctx_index` `url`. | U:core/sandbox/fetch.ts:318-319 | port, S. cmgo redirect loop: C:internal/fetch/fetch.go:131-175 (checks scheme is http(s) only, no downgrade check). Error text would follow cmgo's existing fetch wording; fetch goldens are TS-fork and are unaffected unless a downgrade case is added. |
| T5 | 2.2.9 | 35a67328 (#1465) | `ctx_execute` and `ctx_batch` honor the user's Claude Code `permissions.ask` rules, through the PreToolUse hook: new decision kind `ask` -> `{permissionDecision:"ask", permissionDecisionReason:"context-mode: this call matches your ask rule <pattern>"}`. Deny still wins first. `readUserRules` returns `{deny, ask}`. | U:core/policy/decide.ts:83-86; U:core/policy/user-deny.ts:85; U:adapters/claude-code.ts:230; U:core/contracts/constants.ts:329 | maybe, M. cmgo's PreToolUse matcher is `Bash\|WebFetch\|Agent` (C:internal/install/hooks.go:20), so a `Bash(...)` ask rule is not applied to code run through `mcp__cmgo__ctx_execute` / `ctx_batch`; cmgo's server-side check is deny-only (C:internal/mcpserver/execute.go:105, batch.go:66). Port needs a new matcher entry and a route case. Reason text would be cmgo's own. |
| T6 | 2.2.10 | f313d325 (#1470) | Two changes to user deny rules. (a) Code-text match: for a non-shell `ctx_execute` language, and for inline code after `python -c`, `node -e`, `ruby -e`, `perl -e/-E`, `php -r`, `pwsh -c`, the `Bash(...)` rules are matched against the code text at any word start (`farm` and `os.rmdir` do not match `rm`; `os.system('rm')` does). (b) A settings file that does not parse is skipped and the other files still apply (before: any bad file made the whole read `null`). | U:core/policy/user-deny.ts:280 `codeTextHit`, :95 `readAll`; U:core/policy/decide.ts:188 `inlineCodeHit` | maybe, L. cmgo's deny model is different (extract embedded shell commands from code, `CheckCodeMatch`, C:internal/security/embedded.go:110). Behavior differs by design; a port would replace the extractor. Golden `hooks-pretooluse.json`/security tests would need new cases. |
| T7 | 2.2.11 | cf9ba508 (#1472) | An unknown `ctx_execute` `language` now gives `INVALID_ARGS` naming the JSON-quoted value and the supported ids, instead of `NO_RUNTIME`. | U:core/sandbox/runtimes.ts:142-150 | skip. cmgo's `language` is a closed enum in a strict schema (C:internal/executor/runtime.go:12-18), so the value is rejected earlier. Upstream accepts any program name on PATH; cmgo does not. |
| T8 | 2.2.8 | 57545733 (#1458) | Bare `context-mode` on a pipe starts the MCP server; a known MCP-only host with no `--agent` (Zed) uses the spawn folder. | U:entries/server.ts:365 | skip: other platform |
| T9 | 2.2.12 | 7a85b942 (#1466) | `search.mjs` twin (the no-MCP read-back script printed in replace stubs) reads in order with blank terms and takes an offset. Refactor of ordered read into `store/ordered-read.ts` (`sourceText`, `pageStart`, `pageEnd`) with the same page rules and `More:` line as v2.2.7. | U:core/tools/run-wrapper.ts:195; U:core/store/ordered-read.ts | skip: cmgo has no twin script and no replace stub. The shared refactor does not change the `ctx_search` ordered-read reply. |
| T10 | 2.2.18-19 | d3cd0761, 8fc5b9ce (#1457) | `ctx_*` calls in `execute/batch/index/purge/search` open the store with `{inCall:true}`: a schema step that indexes existing rows is deferred until after the reply. | U:core/tools/execute.ts:159, batch.ts:246, index.ts:130, purge.ts:79 | skip: Node/SQLite store internals |

Tool names, parameters and descriptions: unchanged (no diff in `src/prompt/`, no new tool). The only reply-text changes in tool replies are T4 (fetch error code) and T7 (language error).

## 2. Ranking and snippets

No change (see section 0). Items touching the ranking code path:

| ID | Ver | Commit | Change | Refs | Relevance |
|---|---|---|---|---|---|
| R1 | 2.2.8 | a2ac89bb (#1455) | Recall (post-compaction line-unit ranking) reads FTS index only (rowid, bm25) and loads content rows for the top ranks. | U:core/store/fts.ts:932 `queryUnits` | skip: recall (H4) not ported |
| R2 | 2.2.19 | 54c9cfa6 (#1504) | Recall picks journal rows first, ranks line units only with room left and before a hook deadline (`RECALL_RANK_MARGIN_MS` 1500, `ctx_rank_clock` SQL function every 1021 rowids). | U:core/store/fts.ts:932-1030; U:core/hooks/dispatch.ts:271 | skip: recall not ported |

Goldens `v2-ranking.json` and `v2-units.json` stay valid.

## 3. Hooks (Claude Code events)

| ID | Event | Ver | Commit | Change | Refs | Relevance |
|---|---|---|---|---|---|---|
| H1 | PostToolUse, PreToolUse | 2.2.11 | a5dfdf8f (#1471) | A tool call made from a Claude Code "Code Mode" script has a `tool_use_id` starting `repl_` or `toolu_cc_`; its result goes back to the script, not to the model. Hook now indexes the text but returns allow (no replace) for these ids, for every tool; a script's whole-file Read is not size-denied. Commit message gives the upstream measure: replacing saved 0 model-context bytes and broke the script. Same as the existing `toolu_plugin_` rule (#1402). | U:core/policy/subagent.ts:53 `isScriptCall`; U:core/hooks/dispatch.ts:573,589; U:core/policy/decide.ts:344; U:core/contracts/constants.ts `SCRIPT_CALL_ID_PREFIXES` | maybe, S. cmgo's `posttooluse` replaces a large main-session Bash result by `tool_use_id` (C:internal/hookcmd/hookcmd.go:255-281) and has no check for `repl_` / `toolu_cc_` / `toolu_plugin_` (grep of `internal/` finds none). Would add a skip in the compaction path; a new hooks known-diff row. The upstream claim about Code Mode is from upstream's reading of Claude Code 2.1.331; not verified here. |
| H2 | PostToolUse | 2.2.8, 2.2.12, 2.2.13 | dbf82263 (#1454), 103aee67 (#1474), 68eb7fcd (#1480) | Wording of the replace stub's handle line: `ctx_search({queries:[...], source:"s1"}) (N B); queries:[""] is in order.` became `Cut, N B. Call ctx_search({queries:[...], source:"s1"}) ([""] in order)`; a whole Read gets `REPLACE_READ_LINE`: `Cut, N B, stored whole. Call ctx_search({queries:[""], source:"s1"}) (in order)`. | U:core/contracts/constants.ts:63,74 | maybe (low). cmgo's compaction pointer is the old v2.2.7 text byte for byte (C:internal/compact/compact.go:57; test C:internal/compact/compact_test.go:48), because hook text follows the TS fork. Changing it breaks the parity rule in C:CLAUDE.md unless the owner decides to follow upstream. Hook golden `hooks-strings.json` would change. |
| H3 | PostToolUseFailure | 2.2.8 | 5ad96eb8 (#1449) | Claude Code `PostToolUseFailure` entry takes the same matcher as `PostToolUse`, so a failed third-party `mcp__.*` call is journalled. File: `plugins/claude-code/hooks/claude-code.json` lines 12 and 24 (`...\|mcp__.*`); the PreToolUse line 36 has no `mcp__.*`. | U: plugins/claude-code/hooks/claude-code.json:12,24; build/manifests.ts | skip. cmgo writes its own matcher list (C:internal/install/hooks.go:10, `postMatcher`), TS-fork parity; upstream's journalling of third-party MCP calls is not a cmgo feature. |
| H4 | PostToolUse | 2.2.8 | 4fe8e55c (#1456), e3cb4131 + 48f40114 (#1453) | Claude Code `Edit`/`Write` outputs carry `originalFile` (whole pre-edit file). The journal row body drops it, and the bytes counted as sent are only the model-visible confirmation line (`The file <path> has been updated successfully.` / `File created successfully at: <path>`). | U:adapters/claude-code.ts:54,64,149 | skip. Upstream journal/stats row accounting; cmgo capture is TS-fork (grep `originalFile` in C:internal finds nothing, cmgo does not store it). |
| H5 | PostToolUse | 2.2.19 | 2ecb0da9 (#1507) | In-order read-back of a replaced whole `Read` marks the "lost bet" on the file key; `reserveSource` writes the bet in the same transaction. | U:core/store/lost-bet.ts:56; U:core/store/fts.ts:99,133 | skip: lost bet not ported |
| H6 | PostToolUse | 2.2.8 | f9252691 (#1450) | Pi lowercase `skill` tool maps to canonical `Skill`. | | skip: other platform (Pi) |
| H7 | all | 2.2.13 | e7a45fc1 (#1477) | Hook errors in in-process hosts (Pi, OMP, OpenCode) go to hook log and host channel, not stderr (`reportDetached`). | U:core/hooks/fallback.ts:85 | skip: other platform |
| H8 | spool / exit | 2.2.14 | 812a76df (D-WIN-EXIT-1) | Server exit path no longer calls `closeDb`; one hook output is one write transaction while it fits `INDEX_WRITE_CHUNK`. Motivated by Windows disk fsync times. | U:entries/server.ts:470; U:core/hooks/spool.ts:92 | skip: Windows / Node SQLite |
| H9 | SessionStart(compact) | 2.2.8, 2.2.14 | e530af66 (#1457), 089ddab6 (#1457) | The compact state block is built from `readStateRows` (index-only read of kind/ok/path/turn, bodies read only for rows the block renders). Same output, less read. | U:core/journal/read.ts:32; U:core/hooks/dispatch.ts `compactText` | skip: perf of upstream's journal. State block bytes unchanged. |
| H10 | UserPromptSubmit | 2.2.19 | 4eda4698 (#1505) | Recall read takes each half from an index (`idx_events_worktree_seq`, schema v11). | U:core/journal/read.ts:118 | skip: recall not ported |

## 4. Session state / resume

- `ctx_resume`: only change is `readSessionEvents` -> `readStateRows` (e530af66), U:core/tools/resume.ts:51-53. Reply format, `RESUME_*` lines and state block unchanged. cmgo `v2-state.json` stays valid.
- `<context_mode_state>` block: no format change (render.ts and candidates.ts diff is types only; constants `STATE_BUDGET` 2048, `POINTER_MIN` 640 unchanged).

## 5. Storage / schema

All skip (upstream's own node:sqlite store; cmgo uses ncruces go-sqlite3 with its own migrations).

| ID | Ver | Commit | Change | Refs |
|---|---|---|---|---|
| D1 | 2.2.8-2.2.14 | e530af66, 089ddab6 | Schema v10: `idx_events_session_seq_state` on `events(session_id, seq, kind, ok, path, turn)`. | U:core/store/schema.ts:171 |
| D2 | 2.2.19 | 4eda4698 | Schema v11: `idx_events_worktree_seq` on `events(worktree, seq, session_id, kind)`. | U:core/store/schema.ts:178 |
| D3 | 2.2.18-19 | 2ef6d6b4 (red), 8fc5b9ce, d3cd0761, 31fe3528 | Steps that build an index over existing rows (`indexesRows: true`) are not run inside a hook or a `ctx_*` call; they run after the first reply on a worker thread (`buildAfterReply`, `DEFERRED_STEP_DELAY_MS` 1000). Doctor D8 reports PASS `index build pending (vN; built as v11 after the next ctx_* reply)`. | U:core/store/schema.ts:186-230; U:core/store/deferred.ts:80; U:core/ops/doctor-db.ts:110 |
| D4 | 2.2.20 | 44359004 (#1457) | Dead-project sweep opens another project's store without running schema steps and keeps a store whose main or WAL file mtime is inside the idle window. | U:core/store/cleanup.ts:113-125 |
| D5 | 2.2.18 | 5475f757 (#1501) | A fresh DB runs no statement on the temp handle (Bun 1.4.3 `SQLITE_IOERR_VNODE`). | U:core/store/db.ts createAtomically |

## 6. Stats

No change in v2.2.7..v2.2.20 outside H4 (byte accounting of Edit/Write rows). `ctx_stats` source files are not in the diff list.

## 7. Install / doctor / upgrade

| ID | Ver | Commit | Change | Relevance |
|---|---|---|---|---|
| I1 | 2.2.10 | f313d325 (#1470) | Doctor D10: WARN (another settings file parses) or FAIL (none parses) naming the settings file whose permission rules are skipped. U:core/ops/doctor-env.ts:314, constants `D10_RULES_SKIPPED_*`. | maybe, S. Depends on T6(b). cmgo has `internal/doctor/settings.go`; no check of this kind was looked for here. |
| I2 | 2.2.18 | 505a9f5d (#1486) | Setup treats a distro `claude` launcher (shebang, `export` lines, one `exec /usr/lib/claude-code/claude "$@"`) as the real Claude Code. U:core/ops/plugin-root.ts:105 | skip: Node setup engine (cmgo has its own `install`) |
| I3 | 2.2.19 | 5372d7d1 (#1508) | A `claude plugin list` killed at the time budget reads Claude Code's record on disk (`liveClaudeInstall`) and keeps a good install. U:core/ops/plugin-root.ts:100 | skip: upstream plugin install path |
| I4 | 2.2.18 | e289d700 (#1484), 74dece33 (#1485) | Doctor names the signal or 10 s timeout when a hook ends without exit code; CLI doctor on old Node prints one `NODE_TOO_OLD` line. | skip: Node-only |
| I5 | 2.2.16 | 235fd2fd | `setup --remove` keeps host and user edits made after setup (`dropJsonMember`, OpenCode config). | skip: other platform |
| I6 | 2.2.9-2.2.20 | 30d59e63 (#1467), 5f7965c8 (#1468), 2facb460 (#1497), dc3613f0 (#1494), 6db6be41 (#1482), 9482957b (#1506), 29328e7e (#1475), ede2348b (#1496/#1492/#1488), d5db38ad (#1495), d9733166 (#1476), 6fc513be (#1483), 3a67e46b (r129) | Setup/doctor for qwen, gemini, codex, OpenCode 1.19 (`opencode.jsonc`, bare native entry, update command `opencode plugin context-mode --global --force`), Pi/OMP (`pi update npm:context-mode`, gate), Codex re-approval after each plugin update, SKIPPED lines when Node stops a host. | not relevant: other platform |
| I7 | 2.2.8 | b040f125, 343deb1e | Test fixes (GP3 matcher, cli/help on a pipe). | docs/tests only |

`ctx_upgrade` change: `hostRow` takes `hostMajor` for OpenCode 1 (U:core/tools/upgrade.ts:62); other hosts unchanged. Not relevant: other platform.

## 8. Docs, tests, data, CI (skip)

- 13 `chore(release)` commits (version bumps in `package.json`, plugin manifests, `scripts/release/reach.mjs`, `SHA256SUMS`, built bundles under `plugins/claude-code/`).
- 9 `data:` commits (adoption history) and the `docs(readme): update stats ...` commits; `stats.json`.
- `docs(deviations)` rows and decision-record edits (D-xxx ids), `README.md` line-cap work (#1482), D-1457 profile numbers.
- 49 `test:` commits (red tests for each fix), plus CI-only: bacd67a5/9e868f18 (D-CI-EXITCODE-1, test-process exit code reporter), 58dbacbb and b5098e19 (Windows temp dir in tests), 9bfb7cee (GP8 sweep test).

## 9. Summary by area (counts are items above; an item may group several commits)

| Area | Items | port | maybe | skip |
|---|---|---|---|---|
| Tool surface | T1-T10 | 3 (T1, T2, T3) + T4 = 4 | 2 (T5, T6) | 4 (T7, T8, T9, T10) |
| Ranking / snippets | R1-R2 | 0 | 0 | 2 |
| Hooks | H1-H10 | 0 | 2 (H1, H2) | 8 |
| Session state / resume | 2 notes | 0 | 0 | 2 |
| Storage / schema | D1-D5 | 0 | 0 | 5 |
| Stats | 0 | 0 | 0 | 0 |
| Install / doctor / upgrade | I1-I7 | 0 | 1 (I1) | 6 |
| Docs / tests / data / CI | n/a | 0 | 0 | all |
| Total | 36 items | 4 | 5 | 27 (some items group several commits) |

Version spread of the 4 "port" items: v2.2.8 (T4), v2.2.15 (T1), v2.2.17 (T2, T3). Nothing in v2.2.18, v2.2.19, v2.2.20 reaches a surface cmgo copies, except the three skipped storage/recall items.

## 10. Five most important items

1. T1 + T2 (#1489, #1493; 1748dcba, a3e28011; M together): a handle must act on one source in `ctx_search` (ranked, JSON rows, timeline, position list) and `ctx_purge`. cmgo resolves a handle to its label and then filters by label (C:internal/store/sources.go:61-65 returns `Pick{Label}`; C:internal/store/purge.go:78-84; the ranked filter at C:internal/store/ranking.go:73 is only checked for the `source` option, its label/id use was not traced), so two sources with one label are mixed. `ctx_purge` with a handle deletes every source with that label (`PurgeSource` uses `label = ?`, C:internal/store/purge.go:78-84). That is the destructive case. The upstream commits changed no existing test expectation for other inputs; whether a v2 golden case has two sources with one label was not checked.
2. T3 (#1491, 47e1a623; S): Claude Code 2.1.337+ short scratchpad path. Without it `ctx_execute(file=)` and `ctx_index` get `OUTSIDE_ROOT` for the session scratchpad on newer Claude Code. Touches `scratchpadDir` in open PR #24.
3. T5 (#1465, 35a67328; M): `permissions.ask` bypass through `ctx_execute` / `ctx_batch`. Security-relevant; needs a PreToolUse matcher entry for `mcp__cmgo__ctx_execute|ctx_batch` and an `ask` decision (C:internal/routing/format.go:38 already emits `ask`).
4. H1 (#1471, a5dfdf8f; S): do not compact (replace) a Bash result for `repl_` / `toolu_cc_` (and `toolu_plugin_`) tool-use ids. Needs checking against Claude Code on the real machine, because upstream's rule is a statement about Claude Code's internals (id prefixes taken from the 2.1.331 binary, U:core/contracts/constants.ts `SCRIPT_CALL_ID_PREFIXES` comment).
5. T4 (#1462, 6383249b; S): refuse https -> http redirect in `ctx_index url`. Small and matches a security rule cmgo's fetch lacks.

Next: T6 (#1470, L, rule model differs) and H2 (stub wording; only if the owner wants to follow v2 text over the TS fork).

## 11. Effect on behavior cmgo already ported (open PRs #22-#28)

- PR #24 (ctx_index, walk, allowed roots): T3 changes the scratchpad root lookup (`C:internal/mcpserver/roots.go:77-98`; its comment cites `src/entries/server.ts:159-200`). Nothing else in `ctx_index` path/content/url changed upstream (only `inCall` open, T10). T4 applies to its `url` path.
- PR #25 (ctx_resume, state block, persisted Bash output): upstream block and `ctx_resume` reply are unchanged; `readStateRows` is a read optimization (H9). The persisted-output handling is cmgo's own (C:internal/hookcmd/persisted.go); upstream `D-CC-POINTER-6` text is unchanged except for the `Cut, ...` stub lines in H2. H1 (script calls) changes whether the compaction in C:internal/hookcmd/hookcmd.go:255-281 applies.
- PR #26 (by-agent stats, doctor, hook log cap): no change in upstream's `call_id`/subagent stats code in this range (D-1440 is v2.2.7). Doctor D10 skipped-settings check (I1) is the only doctor item. `hook-errors.log` cap: upstream change is #1477 (`reportDetached`, in-process hosts only), unrelated.
- PR #27 (FTS rowid ranges, 1024 B output chunks): no upstream change to chunking (`chunk.ts` empty diff) or to how chunks are written; upstream's schema v10/v11 are events indexes and do not collide in design (only in version number).
- PR #28 (v2 ranking, snippets, reply shaping, diacritic-free search): no upstream change to `ftsQuery`, `snippet.ts`, `words.ts` or the prompt text; only T1/T2 add an optional id filter to the same query (cmgo would add it beside `Source`, C:internal/store/ranking.go:73).
- PR #22/#23 (v2 surface, search): T1/T2/T7 are the only v2.2.7 surface items that moved. The `ctx_search` card, `Source ... in order` reply and collision lines are unchanged.

## 12. Golden files

- No v2-*.json golden changes by itself: ranking, units, state, index, search descriptions and reply formats are the same.
- If T1/T2 are ported, add cases (two sources, one label, handle `source`) to `v2-search.json` or `v2-tools.json` by `tools/golden-gen/gen-v2.mjs`, run against a scratch copy of v2.2.20 (the v2.2.7 scratch copy lacks the behavior).
- H2 would change `hooks-strings.json` / `HOOKS-KNOWN-DIFFS.md`; H1 would need a new known-diff row; T5/T6 would touch `hooks-pretooluse.json`.
