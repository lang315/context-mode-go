# cmgo: compact Bash output in subagents too (design)

Date: 2026-12-07. Branch `subagent-compact`, stacked on `upstream-v2-ranking` (PR 6b). Owner decisions Q147-Q163 (2026-12-07) and Q165 (2026-12-08). Research: `docs/superpowers/research/2026-12-07-subagent-compact/` (`facts-cmgo.md`, `facts-cc-data.md`, `spike.md`).

Hand-off rule (Q153): the plan goes to the implementer only after #24-#25 are installed live and measured.

## 0. Why

- PostToolUse Bash compaction runs in the main session only (`internal/hookcmd/hookcmd.go:262`). That was the owner's choice (bash-compact spec §7): `ctx_search` is deferred in subagents and only 14% of subagents run ToolSearch, so a subagent could not follow the pointer.
- Subagents produce most of the raw Bash output. Since 2026-11-06, subagent Bash results over 5 KB: 4,855 results, 47.6 MB. A 1 KB replacement would save at most about 42.6 MB. `general-purpose` is 90% of it. Mid-week audit (2026-12-07): 156 subagents made 0 ctx calls, and their raw output over 5 KB was 6.8 MB (79% of their bytes).
- The spike (`spike.md`) removes the old blocker. A subagent can `Read` a file in its session's `tool-results` dir without an allow rule, and Read is never deferred. So the pointer can be a file path instead of only `ctx_search`.

## 1. Scope (Q148)

- Bash only, as in the main session. Read, Grep and WebFetch stay out (Read: breaks Read-then-Edit, bash-compact spec §0; Grep: 0 results over 5 KB in subagents; WebFetch: 14).
- Same conditions as today (bash-compact spec §1, PR 4 spec §7): threshold `CMGO_BASH_COMPACT_MIN_BYTES` (default 5120, `0` = off), `MaxBytes` 30000 unless Claude Code persisted the output, `# cmgo:full` skips, `routing.ReadsFiles` skips, `routing.MCPReady` required, `isImage` skips, a non-empty `tool_use_id` required, the replacement must be shorter.
- New switch (Q151): `CMGO_SUBAGENT_COMPACT=0` turns compaction off in subagents only. Unset or any other value = on. The main session ignores it.
- A call is a subagent call when `agent_id` is a non-empty string, the test `recordCallAgent` uses (PR 5). `agent_type` alone (a main session started with `--agent`) is the main session. Plan review erratum: the spec first said `notNull(agent_id) || notNull(agent_type)`, which would have dropped a `--agent` session's own sources from its state block.

## 2. The full-output file (Q149, Q154, Q155)

Every compaction, main session and subagent, points to a file that holds the whole output.

### 2.1 Claude Code did not persist the output

- Path: `<projects>/<slug>/<sid>/tool-results/cmgo-<tool_use_id>.txt`, with `<projects>` = `<claude dir>/projects`.
- `<slug>` comes from `transcript_path`: its parent dir must be exactly `<projects>/<slug>` (one level), and its base name must be `<sid>.jsonl`. In a subagent, `session_id` and `transcript_path` are the parent's (spike fact 1), so this is the dir where Claude Code puts that session's persisted outputs.
- `<tool_use_id>` must match `^[A-Za-z0-9_-]{1,128}$`. Otherwise no file is written.
- Checks, as `readPersisted` does (PR 4): `transcript_path` is already clean (`filepath.Clean(p) == p`); `<sid>` is not `.` or `..` and contains no `/`; every path part is non-empty and not `.` or `..`; `<projects>/<slug>` exists and is a dir, not a link. `<sid>` and `tool-results` are created with mode 0700 when missing, and must not be links. The file is opened with `O_WRONLY|O_CREATE|O_EXCL|O_NOFOLLOW`, mode 0600.
- Content: exactly `compact.Output(stdout, stderr)`, the text the model would have seen.
- Order: open the store, write the file, then index.
  - If the store open fails, nothing is written or printed (as today).
  - If the index write fails, remove the file and print nothing (as today).
  - If the file write fails (any check, `EEXIST`, a short write), log it to `hook-errors.log`, remove any partial file, and still compact with the old pointer (§3, no file line).
  - A refused path is logged too when `transcript_path` is non-empty, so a config dir that does not match turns the file off visibly.
  - Logged errors name the reason only (the failed check or the errno), never the path: the log must not carry the config dir (`TestPersistedRefused`).
- The dirs below `<projects>/<slug>` are handled through `os.OpenRoot(<projects>/<slug>)`. A Root refuses any link that leads outside it, absolute or not, but it follows a relative link that stays inside `<slug>` (checked with Go 1.27.4). So the `Lstat` checks on `<sid>` and `tool-results` are still needed, and after `OpenRoot` the root must be the same dir that `Lstat` saw (`os.SameFile`), since `OpenRoot` follows a linked `<slug>`. What is left is a swap inside the user's own `<slug>` between check and open, which can only move the write to another session dir of the same project. `Mkdir` returning `EEXIST` (Claude Code made the dir at the same time) is not a failure: `Lstat` again.

### 2.2 Claude Code persisted the output (over 30,000 characters)

- Write no file. Point to `persistedOutputPath`, after the `readPersisted` checks it passes today. In a subagent the path is under the parent's `<sid>` dir (spike fact 2), so the existing `parts[1] == sid` check holds.
- Claude Code's file holds stdout only. When stderr is non-empty, the file line says `stdout` instead of `output` (§3).

### 2.3 Cleanup (Q156)

- At every `serve` start, after `CleanupIfDue`, in the background, `serve` removes `<projects>/*/*/tool-results/cmgo-*.txt` files whose mtime is older than 48 h (`store.BashSourceRetention`). The `bash:` source and the file then expire together.
- Only regular files whose name matches `cmgo-*.txt` are removed. The walk reads `<projects>`, `<slug>`, `<sid>` and `tool-results` with `os.ReadDir` and skips any entry that is a link, at every level (`filepath.Glob` would follow a linked dir). Errors are skipped, not fatal. Claude Code's own files are never touched.
- The sweep runs in `serve`, never in `cmgo-hook`. It is not tied to the daily `last_cleanup` gate, because `CleanupIfDue` does not report whether it ran. It is cheap: there were 117 `tool-results` dirs with 458 files on 2026-12-07 (Q160).

### 2.4 Nothing in cmgo blocks the Read

- `routing.Route` has no `Read` case, so PreToolUse passes a Read through. The `Read(...)` deny rules (`internal/security`) apply only to `ctx_index` `path` and `ctx_execute` `file`. The only `Read` deny rule in the owner's settings is for a path outside `~/.claude` (checked 2026-12-07).
- PostToolUse capture already records every Read, a subagent's included, as a `file_read` event (`capture/tools.go:59`). A recovery Read adds one such event, like any other Read. This is TS parity, so it is not filtered.
- An agent type with Bash but no Read cannot follow the file line. It still has `ctx_search` or a re-run, and the audit shows it.

## 3. Replacement text (Q158)

The head, the matching middle lines and the tail stay as `compact.Text` makes them. The pointer at the end changes:

- File written (§2.1) or persisted (§2.2):

  ```
  Full output: "<path>" (Read it with offset and limit; they count lines.)
  ctx_search({queries:["<intent>"], source:"<handle>"}) (<n> B); queries:[""] is in order.
  ```

  - The second line is `compact.HandleLine` unchanged (v2's REPLACE_HANDLE_LINE).
  - `<path>` is quoted with `hookio.QuoteString`.
  - With §2.2 and a non-empty stderr, the first line starts `Full stdout:` instead of `Full output:`.
  - When a line of the file is over 25,000 bytes (Q161; this replaces Q158's "about 80 KB"), the parenthesis becomes `(a line is too long for Read; use ctx_search.)`. Read refuses a call over 25,000 tokens (spike fact 5), and a token is at least one byte, so a line of at most 25,000 bytes can always be read. With §2.1 the file is at most 30,000 B, so this case is rare there.
  - The `Verbatim: re-run …` sentence is dropped: the file is verbatim. `# cmgo:full` still skips compaction. This changes the main-session text too (Q163).
- No file (§2.1 write failed): today's `compact.Pointer`, unchanged.
- `compact.PersistedLine` goes away; the new file line replaces it.
- The size check (`worst`) and the stats' `returned` use the text with the file line. The no-file fallback is shorter, so the check still holds.

## 4. Subagent sources stay out of the state block (Q157)

- Migration 11: `ALTER TABLE sources ADD COLUMN agent_type TEXT NOT NULL DEFAULT ''`. Older binaries ignore the column; rows they write get `''`.
- `IndexBashOutput` takes the agent type. A subagent compaction stores `agent_type` from the payload, or `subagent` when only `agent_id` is set, as `recordCallAgent` does (`callagent.go:25`). Main-session rows and every other writer store `''`.
- `StateInput` adds `AND agent_type = ''` to its sources query, so the 85-row list (`stateSources`) keeps the main session's sources. Subagent compactions use the parent's `session_id`, about 150 a day, and would otherwise push them out.
- `ctx_search` is unchanged: subagent sources are found like any other `bash:` source in scope.
- Retention is unchanged: `bash:%` sources are deleted after 48 h.

## 5. Stats

- Subagent compactions add to the same `bash-compact` `tool_stats` row of the session window as main-session ones (`returned`, `kept`). `ctx_stats` and the status line show the sum. No new row, no new display.
- So the `By agent` block of `ctx_stats` (PR 5) counts subagent compactions in its `main session` row: that row is the session totals minus the ctx_* rows of `call_agents`. Accepted (Q165); the `stats:by-agent` row of `KNOWN-DIFFS.md` says so.
- The audit (§6) tells the two apart from the transcripts and from `sources.agent_type`.

## 6. Audit and rollback (Q151, Q159)

- Rollback (Q151): after 200 subagent compactions (Q162; the same count as bash-compact spec §5), if subagent M3 < 0 or subagent M2 > 30%, the default becomes off (one-line code change). The owner can turn it off at once with `CMGO_SUBAGENT_COMPACT=0`.
- Audit (Q159): `tools/audit/compact_audit.py`:
  - also reads `<projects>/*/*/subagents/agent-*.jsonl`;
  - reports main and subagent separately;
  - takes subagent M1 from the transcripts: the `(<n> B)` of the handle line minus the bytes of the replacement, capped at 30000, and 0 for a persisted output (as `kept` is); main-session M1 is the DB `kept` minus subagent M1, and the DB count is compared with main plus subagent transcript counts;
  - counts as recovery, within 3 tool calls: a Read of the named file, a Bash call whose command contains the named file's path (grep, sed, cat on it; erratum from the whole-branch review), a `ctx_search` naming the handle, or a re-run of the same command. M3 subtracts the bytes those calls returned;
  - replaces the stale `LABEL_RE` with the current pointer format.
- The main-session recovery definition changes too (a Read of the file now counts), so main-session M2 after this change is not directly comparable with the measurement weeks before it.

## 7. Tests

- `compact`: the new pointer for each case of §3 (written file, persisted with and without stderr, a line over 25,000 bytes, no file).
- `hookcmd`, with a scratch `CLAUDE_CONFIG_DIR`:
  - a subagent payload over the threshold is compacted;
  - the file holds the exact output, mode 0600, and the dirs are created 0700;
  - `CMGO_SUBAGENT_COMPACT=0` gives no output in a subagent and still compacts in the main session;
  - a main-session payload gets the file too;
  - each refusal writes no file and falls back to the old pointer: a `transcript_path` outside `<projects>/<slug>`, a base name that is not `<sid>.jsonl`, a `tool_use_id` with `/`, a `tool-results` dir that is a link, an existing file;
  - a store error removes the file and prints nothing;
  - the persisted path in a subagent payload.
- `store`: migration 11; `StateInput` skips `agent_type <> ''` rows and still returns 85 main rows when subagent rows are newer.
- `serve` sweep: removes an old `cmgo-*.txt`, keeps a new one, keeps Claude Code's own `*.txt`, does not follow a link.
- Bench: `bench/hook-latency.py` gains `posttooluse bash compact + file (20 KB)`, gated at `COMPACT_LIMIT_MS` (25 ms, bash-compact spec §6) like the case without the file; the general hook limit of 10 ms applies to the other cases (one file write of at most 30 KB per compaction).

## 8. Docs and parity rows to update

- `testdata/golden/V2-KNOWN-DIFFS.md` row `handle-escape`: it describes the `Verbatim: re-run …` sentence. Change it to the file line of §3. It is a note-only row (`h-line` still compares `compact.HandleLine`).
- Existing tests that assert the old text: `internal/compact/compact_test.go`, `internal/hookcmd/compact_test.go`, `internal/hookcmd/persisted_test.go`.
- CLAUDE.md, hooks paragraph: "compacts a large main-session Bash result" becomes main session and subagents, plus the file and the sweep; config list: `CMGO_SUBAGENT_COMPACT`; store paragraph: `sources.agent_type`, migration 11. The reviewer makes these edits.

## 9. Out of scope

- Read, Grep and WebFetch compaction in subagents.
- PreToolUse routing in subagents (unchanged).
- A per-agent row in `ctx_stats`.
- Deleting the files when `ctx_purge` deletes a session (they expire in 48 h).
