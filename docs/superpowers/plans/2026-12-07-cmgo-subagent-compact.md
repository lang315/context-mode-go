# cmgo subagent Bash compaction Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Compact large Bash results in subagents as in the main session, with the whole output in a file the model can Read, and keep subagent sources out of the state block.

**Architecture:** `compactBash` stops skipping subagent calls (unless `CMGO_SUBAGENT_COMPACT=0`). Every compaction writes the output to `<projects>/<slug>/<sid>/tool-results/cmgo-<tool_use_id>.txt` (or points to Claude Code's persisted file) and names it in a new first pointer line. Migration 11 adds `sources.agent_type`, which the state block filters on. `serve` sweeps old `cmgo-*.txt` files at start. `compact_audit.py` measures subagents apart from the main session.

**Tech Stack:** Go 1.27, ncruces go-sqlite3, Python 3 (audit script, stdlib only).

**Spec:** `docs/superpowers/specs/2026-12-07-cmgo-subagent-compact-design.md` (all of it; decisions Q147-Q163). Facts: `docs/superpowers/research/2026-12-07-subagent-compact/` (`facts-cmgo.md`, `spike.md`).

Hand-off (Q153): give this plan to the implementer only after #24-#25 are installed live.

The owner approved this plan and Q165 on 2026-12-08.

## Global Constraints

- Branch `subagent-compact` (stacked on `upstream-v2-ranking`). If 6b changed after `12e85b6`, rebase on its tip first. Do not push.
- Migration 11, appended to `migrations` in `internal/store/store.go`, is exactly `ALTER TABLE sources ADD COLUMN agent_type TEXT NOT NULL DEFAULT ''`. Never edit an existing entry. `LatestSchema()` becomes 11.
- Switch: `CMGO_SUBAGENT_COMPACT=0` turns compaction off in subagents only; unset or any other value = on. The main session ignores it.
- A call is a subagent call when `agent_id` is a non-empty string (as `recordCallAgent`, `callagent.go:19`). Its agent type is the `agent_type` string when non-empty, else `subagent` (as `recordCallAgent`, `callagent.go:25`). `agent_type` alone (a `--agent` main session) is the main session: compacted, `agent_type` `''`, the switch does not apply.
- Logged errors name the failed check or the errno, never a path (`TestPersistedRefused`, `persisted_test.go:209`). `os` and `os.Root` errors are `*fs.PathError` with a path in them: return `.Err` (the errno) wrapped with the check name, never the `*fs.PathError` itself.
- File line text (spec §3), exact:
  - `Full output: "<path>" (Read it with offset and limit; they count lines.)`
  - `Full stdout:` instead of `Full output:` when the file is Claude Code's persisted file and stderr is non-empty.
  - `(a line is too long for Read; use ctx_search.)` instead of the parenthesis when a line of the file's content is over 25,000 bytes.
  - `<path>` is quoted with `hookio.QuoteString`. The line is followed by `\n` and `compact.HandleLine(intent, handle, n)`.
- No file (write refused or failed): the pointer is `compact.Pointer`, unchanged.
- File: mode 0600, opened `O_WRONLY|O_CREATE|O_EXCL|O_NOFOLLOW`. Created dirs `<sid>` and `tool-results`: mode 0700. Content is exactly `compact.Output(stdout, stderr)`.
- Sweep: `cmgo-*.txt` regular files under `<projects>/*/*/tool-results/` with mtime older than `store.BashSourceRetention` (48 h). `Lstat`, never follow a link, skip errors.
- `cmd/cmgo-hook` must not import `mcpserver`, `executor`, `fetch` or `walk`.
- cmgo is installed live: run binaries only with `CMGO_DIR`, `HOME` and `CLAUDE_CONFIG_DIR` in scratch. No `go install`, `cmgo install` on the real home, npm, node or `claude`. Never touch `~/.claude/cmgo` or `~/.claude/projects` from a test.
- Commits in English, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Import grouping: stdlib, blank line, module imports.
- Do not edit CLAUDE.md or the spec: send proposed CLAUDE.md text at checkpoint C (spec §8).

## Review Focus

1. A real Claude Code payload always has `transcript_path`, but existing tests send none. With no `transcript_path` there is no file, and the old `compact.Pointer` is printed. Existing main-session tests must pass unchanged for that reason, not because the file path was skipped by accident. Test: `TestCompactNoTranscriptOldPointer` (Task 4).
2. The output is written to a file but the index write fails: the file must be removed and nothing printed. Otherwise an orphan file with no handle is left. The file is written only after `openStore` succeeds, so a busy DB at open writes nothing. Test: `TestCompactFileRemovedOnIndexError` (Task 4), which fails at index time, not at open.
3. Two hooks for the same `tool_use_id` (a retry): the second finds the file (`EEXIST`), must not overwrite it, and falls back to the old pointer. Test: `TestWriteFullExists` (Task 3).
4. A subagent payload whose `transcript_path` is the subagent's own `…/<sid>/subagents/agent-*.jsonl` (not seen in the spike, but possible in a later Claude Code): the parent-dir check fails, so no file is written. Compaction still happens with the old pointer. Test: `TestFullPathRefusals` (Task 3) includes this path.
5. The state block when a session has 85 or more main sources and newer subagent sources: it must list the 85 newest main ones. Test: `TestStateInputSkipsAgentSources` (Task 2).

---

### Task 1: File line text

**Files:**
- Modify: `internal/compact/compact.go` (add `FileLine`; `PersistedLine` stays until Task 4)
- Test: `internal/compact/compact_test.go`

**Interfaces:**
- Produces: `const ReadLineMaxBytes = 25000`; `func FileLine(path string, stdoutOnly bool, content string) string`, which returns the first pointer line with no trailing newline.

- [ ] **Step 1: Write the failing test** `TestFileLine`, a table test:
  - `FileLine("/a/b.txt", false, "x\n")` == `Full output: "/a/b.txt" (Read it with offset and limit; they count lines.)`
  - `FileLine("/a/b.txt", true, "x\n")` starts with `Full stdout: "/a/b.txt"`.
  - content `strings.Repeat("a", 25000)+"\n"` gives the normal parenthesis.
  - content `"x\n"+strings.Repeat("a", 25001)` gives `Full output: "/a/b.txt" (a line is too long for Read; use ctx_search.)`.
  - path `/a/"q".txt` is quoted as `"/a/\"q\".txt"`.
- [ ] **Step 2: Run** `go test ./internal/compact -run TestFileLine -count=1`. Expected: FAIL, `undefined: FileLine`.
- [ ] **Step 3: Implement `FileLine`.** Scan the lines of `content` for one longer than `ReadLineMaxBytes`; no allocation per line. Do not remove `PersistedLine` here: `hookcmd.go:299` and `persisted_test.go:99` use it until Task 4, and every commit must build.
- [ ] **Step 4: Run** `go test ./internal/compact -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(compact): file line for the full-output pointer`.

### Task 2: Migration 11, agent type, state block filter

**Files:**
- Modify: `internal/store/store.go` (migration 11), `internal/store/bashcompact.go` (`IndexBashOutput`), `internal/store/state.go:41-42` (sources query)
- Modify, for the new parameter and version: `internal/store/{sources,bashcompact,storage,stats,agents,typo}_test.go`, `internal/mcpserver/search_test.go:255`, and `internal/hookcmd/hookcmd.go:322` (pass `""` for now; Task 4 passes the agent type)
- Test: `internal/store/state_test.go`, `internal/store/bashcompact_test.go`, new `TestMigration11` in `internal/store/bashcompact_test.go`

**Interfaces:**
- Produces: `func (s *Store) IndexBashOutput(k Key, label, raw string, chunks []Chunk, returned, kept int64, agentType string) (int64, error)`. `agentType` is `""` for the main session.

- [ ] **Step 1: Write the failing tests:**
  - `TestMigration11`: `openAtVersion(t, path, 10, <one sources row>)`, then `Open`. Assert `SchemaVersion() == 11`, `LatestSchema() == 11`, and the row's `agent_type` is `''`.
  - `TestIndexBashOutputAgentType`: index with `"general-purpose"`; `SELECT agent_type FROM sources WHERE id = ?` returns `general-purpose`. Index with `""` and get `''`.
  - `TestStateInputSkipsAgentSources`: 90 main sources via `indexIn`, then 10 `IndexBashOutput` rows with agent type `Explore` in the same project and session. `StateInput("/p","s1")` returns 85 sources: the last 85 main ones in id order, none of them agent rows.
  - Change `v != 10 || LatestSchema() != 10` to `11` in `agents_test.go:23`, `storage_test.go:56` and `typo_test.go:23`. Pass `""` as the new last argument at every existing `IndexBashOutput` call site.
- [ ] **Step 2: Run** `go test ./internal/store -run 'TestMigration11|TestIndexBashOutputAgentType|TestStateInputSkipsAgentSources' -count=1`. Expected: FAIL to compile (too many arguments), then FAIL on the version.
- [ ] **Step 3: Implement.**
  - Append migration 11 (Global Constraints).
  - `IndexBashOutput` sets `agent_type` in the same transaction, after `insertSource`, only when `agentType != ""`.
  - `StateInput` adds `AND agent_type = ''` to the inner sources query.
- [ ] **Step 4: Run** `go build ./... && go test ./internal/store ./internal/mcpserver ./internal/hookcmd -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): migration 11, sources.agent_type, state block skips subagent sources`.

**Checkpoint A** (Tasks 1-2): report to the reviewer. Include gofmt, vet, `go test ./internal/compact ./internal/store ./internal/mcpserver -count=1`, and the `-race` tail for `./internal/store`.

### Task 3: Full-output file and sweep

**Files:**
- Create: `internal/hookcmd/fullfile.go`
- Modify: `cmd/cmgo/serve.go` (sweep after `CleanupIfDue`)
- Test: `internal/hookcmd/fullfile_test.go`

**Interfaces:**
- Produces:
  - `func fullPath(claudeDir, transcriptPath, sid, toolUseID string) (string, error)`: pure, no I/O. Returns `<claudeDir>/projects/<slug>/<sid>/tool-results/cmgo-<toolUseID>.txt`, or an error naming the failed check, with no path in it (e.g. `full-output file: transcript_path not under projects/<slug>`), when:
    - `filepath.Clean(transcriptPath) != transcriptPath`;
    - its dir is not exactly `<claudeDir>/projects/<one part>`;
    - its base name is not `<sid>.jsonl`;
    - `sid` is empty, `.`, `..`, or holds `/`;
    - `toolUseID` does not match `^[A-Za-z0-9_-]{1,128}$`.
  - `func writeFull(path, text string) error`:
    - `<projects>/<slug>` must `Lstat` as a dir, not a link; then `os.OpenRoot` it, require `os.SameFile(rootStatOfDot, lstatInfo)` (`OpenRoot` follows a linked `<slug>`), and do every later step through the root;
    - `<sid>` and `tool-results` are created 0700 (`root.Mkdir`) when missing; `EEXIST` from `Mkdir` is not an error. Then each must `root.Lstat` as a dir, not a link;
    - the file is opened with `root.OpenFile` and the flags and mode of Global Constraints;
    - on a write or close error it removes the file with `root.Remove` and returns the error;
    - returned errors carry no path (wrap the check name or the errno only).
  - `func SweepFullFiles(claudeDir string, now time.Time) int`: the sweep of Global Constraints. Returns the number removed.

- [ ] **Step 1: Write the failing tests** (all paths under `t.TempDir()`):
  - `TestFullPathOK`: transcript `<c>/projects/-p/abc.jsonl`, sid `abc`, id `toolu_01X` gives `<c>/projects/-p/abc/tool-results/cmgo-toolu_01X.txt`, nil.
  - `TestFullPathRefusals`, a table where each row gives an error that contains neither `<c>` nor the id:
    - transcript `<c>/projects/-p/abc/subagents/agent-1.jsonl`;
    - transcript `<c>/other/-p/abc.jsonl`;
    - transcript `<c>/projects/abc.jsonl`;
    - base `xyz.jsonl` with sid `abc`;
    - sid `a/b` (transcript `<c>/projects/-p/a/b.jsonl`); sid `""` (transcript `<c>/projects/-p/.jsonl`);
    - id `a/b`; id `..`; id 129 bytes;
    - transcript `<c>/projects/-p/../x/abc.jsonl` (not clean);
    - sid `..` with transcript `<c>/projects/-p/...jsonl`; sid `.` with transcript `<c>/projects/-p/..jsonl`. Each sid row must pass the base-name check, so it is the sid check that refuses it.
  - `TestWriteFull`: the `-p` dir exists, `<sid>` does not. After `writeFull`, the content is exact, the file mode is 0600, and the dirs are 0700.
  - `TestWriteFullExists`: a second `writeFull` to the same path returns an error that contains neither `<c>` nor `cmgo-`, and leaves the first content.
  - `TestWriteFullLinks`: each of these returns an error and writes nothing through the link:
    - `<sid>` is a relative symlink to a sibling dir inside `<slug>` (`abc -> other`; `os.Root` alone would follow it);
    - `tool-results` is a relative symlink `../other/tool-results` inside `<slug>`;
    - `<slug>` is a symlink to a real dir elsewhere (caught by the `Lstat` before `OpenRoot` or by `SameFile`);
    - the file path is a dangling symlink.
    Use relative links: an absolute link is refused by `os.Root` itself, so it would not test the plan's checks.
  - `TestSweepFullFiles`:
    - removes a `cmgo-a.txt` with mtime now-49h;
    - keeps a `cmgo-b.txt` with mtime now-1h, a `bg72epakm.txt` with mtime now-49h, and a `cmgo-c.txt` that is a dir;
    - skips a `cmgo-d.txt` symlink (with mtime now-49h): neither the link nor its target is removed;
    - skips an old `cmgo-e.txt` reached through a `<sid>` dir that is a symlink to a dir outside `projects`.
    - Returns 1.
- [ ] **Step 2: Run** `go test ./internal/hookcmd -run 'TestFullPath|TestWriteFull|TestSweepFullFiles' -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the three functions in `fullfile.go`.
  - `SweepFullFiles` walks `<claudeDir>/projects`, then `<slug>`, `<sid>`, `tool-results` with `os.ReadDir`, and skips every entry whose `Type()` has `os.ModeSymlink`, at every level (`filepath.Glob` follows linked dirs). It removes `cmgo-*.txt` entries that are regular files with mtime older than 48 h.
  - In `serve.go`, right after the `CleanupIfDue` block, add `go hookcmd.SweepFullFiles(cfg.ClaudeDir, time.Now())`, and import `internal/hookcmd` in `serve.go` (imports are per file).
- [ ] **Step 4: Run** `go test ./internal/hookcmd -run 'TestFullPath|TestWriteFull|TestSweepFullFiles' -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(hookcmd): full-output file writer and sweep`.

### Task 4: Hook wiring

**Files:**
- Modify: `internal/hookcmd/hookcmd.go` (`compactBash`, lines ~255-331)
- Modify: `internal/compact/compact.go` (remove `PersistedLine` and its test)
- Modify: `testdata/golden/HOOKS-KNOWN-DIFFS.md` row `posttooluse:bash-compact`, `testdata/golden/V2-KNOWN-DIFFS.md` row `handle-escape`, `testdata/golden/KNOWN-DIFFS.md` row `stats:by-agent`
- Test: `internal/hookcmd/compact_test.go`, `internal/hookcmd/persisted_test.go`, new `internal/hookcmd/subagent_compact_test.go`

**Interfaces:**
- Consumes: `compact.FileLine` (Task 1), `IndexBashOutput(..., agentType)` (Task 2), `fullPath`, `writeFull` (Task 3).

Flow of `compactBash` after this task:
1. Drop the `agent_id`/`agent_type` skip. Skip a subagent call (Global Constraints) only when `h.getenv("CMGO_SUBAGENT_COMPACT") == "0"`.
2. Keep all other conditions.
3. Persisted: the pointer is `compact.FileLine(persisted, stderr != "", text) + "\n" + compact.HandleLine(...)`.
4. Not persisted: when `fullPath(h.cfg.ClaudeDir, transcript_path, h.sid, id)` returns no error, the pointer is `compact.FileLine(path, false, output) + "\n" + compact.HandleLine(...)`; else `compact.Pointer`, and, when `transcript_path` is non-empty, `fullPath`'s error is kept to return. It is returned (so logged) on every exit after this step, early ones included (`worst` too long, `openStore` error).
5. Compute `worst` with that pointer, and check it as today.
6. `openStore` (as today; on error return, nothing written). Then, not persisted with a path: call `writeFull(path, output)`.
   - On error, keep the error to return (logged), and switch the pointer to `compact.Pointer`.
   - Recompute nothing else: the fallback is shorter.
7. Call `IndexBashOutput` with the agent type (`""` in the main session).
   - On error, remove the file if this hook wrote it (through the same `os.Root`, or drop the remove's error: it carries the path). Print nothing and return the error.
8. Print. Return the joined errors.

- [ ] **Step 1: Write the failing tests.** Use `persistedEnv` for a `CLAUDE_CONFIG_DIR`, and create `<c>/projects/-p/`. Add `transcript_path:"<c>/projects/-p/s1.jsonl"` to the payloads.
  - `TestCompactSubagent`: `compactInput` plus `,"agent_id":"a1","agent_type":"Explore","transcript_path":…`.
    - The output stdout has the suffix `compact.FileLine(path, false, bigStdout()) + "\n" + compact.HandleLine("go test ./...", handle, len(bigStdout()))`, with the handle of the new source.
    - The file at `<c>/projects/-p/s1/tool-results/cmgo-tu1.txt` equals `bigStdout()`.
    - The source row has `agent_type = 'Explore'`.
  - `TestCompactSubagentNoType`: only `agent_id` gives `agent_type = 'subagent'`.
  - `TestCompactAgentTypeOnly`: only `agent_type` (a `--agent` main session), with `CMGO_SUBAGENT_COMPACT=0`: compacted, `agent_type = ''`.
  - `TestCompactRefusedPathLogged`: `transcript_path` outside `<c>/projects`: old pointer, and `hook-errors.log` (`<CMGO_DIR>/hook-errors.log`) has one line that contains neither `<c>` nor `cmgo-tu1`.
  - `TestCompactSubagentOff`: env `CMGO_SUBAGENT_COMPACT=0`. A subagent payload prints nothing; the same payload without agent keys is compacted.
  - `TestCompactMainFile`: a main-session payload with `transcript_path` gets the file line and the file; `agent_type` is `''`.
  - `TestCompactNoTranscriptOldPointer`: `compactInput` with no `transcript_path` ends with `compact.Pointer(...)` text (`Verbatim: re-run`), and writes no file under `<c>/projects`.
  - `TestCompactFileExistsFallsBack`: pre-create the `cmgo-tu1.txt` file with `"old"`. The output ends with the `Verbatim: re-run` sentence, the file still holds `"old"`, the hook still exits 0, and `hook-errors.log` contains neither `<c>` nor `cmgo-tu1`.
  - `TestCompactFileRemovedOnIndexError`: with `transcript_path`, first open the DB once (so it exists and migrates), then add `CREATE TRIGGER t BEFORE INSERT ON source_text BEGIN SELECT RAISE(ABORT,'x'); END` through a writable `sql.Open("sqlite3", path)` (not `metaDB`, which is read-only, `sessioncc_test.go:33`). Nothing is printed, no `cmgo-tu1.txt` remains, and `hook-errors.log` holds the trigger's `x` error and no file-write error (proof the write succeeded and the index failed).
  - `persisted_test.go`:
    - change the `PersistedLine` expectation in `TestPersistedReplaced` (`persisted_test.go:99`) to the file line;
    - with stderr non-empty, assert `Full stdout: "<path>"`;
    - in `TestPersistedSingleLine` (content is one 1 MiB line), assert the stdout ends with the file line carrying `(a line is too long for Read; use ctx_search.)` plus the handle line;
    - add a subagent variant of `TestPersistedReplaced`: no `cmgo-*.txt` is written.
  - `TestHookPostToolUseBashCompactSkips` row `subagent` (`compact_test.go:118`) now expects a compaction. Move it out of the skip table; `TestCompactSubagentOff` covers the skip.
- [ ] **Step 2: Run** `go test ./internal/hookcmd -count=1`. Expected: FAIL on the new tests, except `TestCompactSubagentOff` and `TestCompactNoTranscriptOldPointer`, which already pass and stay as regression guards.
- [ ] **Step 3: Implement the flow above.** Read `transcript_path` from `h.in` with `h.in.String`.
- [ ] **Step 4: Update the three known-diff rows, and remove `compact.PersistedLine` and its test.**
  - `posttooluse:bash-compact`: "A main-session Bash result" becomes "A Bash result, in the main session or a subagent (off in subagents with `CMGO_SUBAGENT_COMPACT=0`)". Replace "plus how to re-run it verbatim" and "with the file path in place of the re-run line" with the file line of spec §3 and the fallback.
  - `handle-escape`: describe the `Full output: …` line, and the `Verbatim: re-run …` sentence only as the no-file fallback.
  - `stats:by-agent` (`KNOWN-DIFFS.md:81`): add that the `main session` row also holds subagent Bash compactions, since they share the session's `bash-compact` row (spec §5).
- [ ] **Step 5: Run** `go test ./... -count=1` and `go vet ./...`. Expected: PASS, all packages.
- [ ] **Step 6: Commit** `feat(hookcmd): compact Bash in subagents, full-output file pointer`.

**Checkpoint B** (Tasks 3-4): report gofmt, vet, `go test ./... -count=1`, and the `-race` tail for `./internal/hookcmd ./internal/store`. Also report `go list -deps ./cmd/cmgo-hook | grep -E 'mcpserver|executor|fetch|walk'` (expected: empty).

### Task 5: Audit for subagents (Q159)

**Files:**
- Modify: `tools/audit/compact_audit.py`, `tools/audit/README.md` (one line for the new output)

**Interfaces:** none (a standalone script).

- [ ] **Step 1: Extend `self_test()` first**, with transcript lines built in the test:
  - a Bash result whose text ends with the new two-line pointer (`Full output: "/x/cmgo-t1.txt" …\nctx_search({queries:["i"], source:"s1a"}) (20000 B); …`), followed by a `Read` of `/x/cmgo-t1.txt`. `scan` returns one compaction, recovered, with `back` = the Read result's size, and `full` = 20000.
  - the same pointer followed by `ctx_search` with `source:"s1a"`: recovered.
  - the old pointer (`compact.Pointer` text, no file line) followed by a re-run with `# cmgo:full`: recovered.
  - an unrelated Read: not recovered.
- [ ] **Step 2: Run** `python3 -I tools/audit/compact_audit.py --self-test`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Replace `LABEL_RE` with a regex on the handle line, `source:"(s[0-9a-z]+)"\}\) \((\d+) B\)`, and a second one for the file line, `Full (?:output|stdout): ("(?:[^"\\]|\\.)*")`. Decode the path with `json.loads`.
  - Recovery within `WINDOW` calls: a `Read` whose `file_path` is that path; a `ctx_search` whose `source` is the handle; a re-run (as today).
  - `scan` returns `full` (the `(<n> B)` number), the result's own size and whether a `Full …` line names a Claude Code file (not `cmgo-*.txt`, i.e. persisted). Per compaction, M1 = `min(full - size, 30000)`, or 0 when persisted (as `kept`).
  - `main` also globs `ROOT/*/*/subagents/agent-*.jsonl` and prints two blocks, `main session` and `subagents`:
    - subagents take M1 from the transcripts;
    - main M1 = DB `kept` minus subagent M1;
    - the DB-vs-transcript count warning compares DB `calls` with main plus subagent transcript counts.
  - Rewrite the existing `self_test` cases that use the old `[cmgo: the full output is indexed as` text to the current pointer; they break when `LABEL_RE` goes.
  - Subagent verdict (Q151, Q162): `not enough data` under 200 compactions; `roll back: default off (Q151)` if M3 < 0 or M2 > 30%; else `keep`.
  - The main-session verdict lines stay as they are.
  - Keep `--since`. Read-only on `~/.claude`, as today.
- [ ] **Step 4: Run** `python3 -I tools/audit/compact_audit.py --self-test`. Expected: PASS. Do not run it on the real `~/.claude`; the reviewer does that. Do not commit `bench/__pycache__` or `tools/audit/__pycache__`.
- [ ] **Step 5: Commit** `tools: compact audit measures subagents and file reads`.

**Checkpoint C** (all tasks): send:
- gofmt; vet; `go test ./... -count=1`; the `-race` tail for `./...`;
- `python3 -I bench/hook-latency.py bin/cmgo-hook 200`, with the load average (p95 must stay ≤ 10 ms; spec §7);
- the proposed CLAUDE.md text (spec §8).

The reviewer runs the audit read-only on the real transcripts and a fresh whole-branch review.
