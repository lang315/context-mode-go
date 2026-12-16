# Gap analysis: cmgo core layer vs upstream context-mode v2.2.7

Method: static read only. Upstream = shallow clone `.../scratchpad/upstream-v2` (src/core/{store,index,sandbox,ops,project,contracts,lifecycle,policy}, src/cli, src/setup, skills/, docs/). No CHANGELOG or release-notes file exists in the clone; the v2 bugfix history was taken from `docs/architecture/DEVIATIONS.md` (368 rows, each with issue number, cause, fix). cmgo = /Users/lang/GolandProjects/github.com/lang315/context-mode-go (paths below relative to it). Nothing was executed against cmgo; "bypass" claims come from reading the regex/glob code, not from a repro. Size: S <= 1 day-ish small patch, M = a few files + tests, L = new subsystem. Sec = security fix.

Upstream paths are under `<clone>/src/core/` unless noted.

---

## A. BUGFIX THAT APPLIES (cmgo has the same defect or the same exposure)

### C1 (Sec, S-M) User Bash deny rules not applied to non-shell ctx_execute code
- Upstream: v2.2.5 D-1433-DENY-CODE-1, `policy/decide.ts:135` (`isShellLanguage(...) ? shellHit(...) : matchesAnyDenyPattern(code, rules)`), `policy/user-deny.ts:matchCommand/literalsPresent`. Every non-shell language gets the Bash deny globs matched against the whole code text (so `open('.../secrets.env')` is caught by `Bash(*secrets.env*)`). A `cmd:*` rule anchors at code start so `print('rm -rf x')` stays allowed. Documented as call-text matching, not an OS sandbox.
- cmgo: `internal/security/embedded.go:100-125` `CheckCodeMatch`: for non-shell languages only extracts embedded shell commands through a fixed regex list (`os.system`, `subprocess.*`, `exec`, `spawn`, `system`, backticks, `exec.Command`, php, `Command::new`). Languages perl, r, elixir, csharp have no pattern at all. File-path rules like `Bash(cat *secrets*)` never see `open()`/`fs.readFileSync()`.
- Why: deny rules are the only guard on what the model can run through ctx_execute; Python/JS reading a denied file is the obvious bypass.
- Fix shape: after the embedded-command scan, also run `matchCommand` on whole code for non-shell languages (cmgo regexes are linear RE2, so the v2 D-DENY-LINEAR-1 DoS concern does not apply).

### C2 (Sec, S) Bash deny glob containing a colon is parsed as a `cmd:args` prefix rule
- Upstream: `policy/user-deny.ts:commandStarts` treats `:*` only as a trailing suffix; any other `:` is a literal.
- cmgo: `internal/security/settings.go:189-201` `globToRegex` does `strings.Cut(glob, ":")` on the first colon anywhere. `Bash(curl http://evil*)` becomes `^curl http(\s//evil.*)?$`, which does not match `curl http://evil.com`. Same for `Bash(git push origin:feature*)`, URLs, `host:port`, python `-c` snippets. The deny silently never fires. (Inherited from TS security.ts:69-90.)
- Why: deny rules with URLs/ports are common; failure is silent.
- Fix: treat as prefix rule only when glob ends with `:*`.

### C3 (Sec, S) `*` in a Bash glob does not cross newlines
- Upstream: `user-deny.ts` header "Command mode: * is any run of chars (newlines too)".
- cmgo: `settings.go:203-207` `convertGlobPart` maps `*` to `.*` without `(?s)`; in RE2 `.` stops at `\n`. A multi-line command or code body (heredoc, python source) is not matched by `Bash(rm *)` style rules when checked as one string (shell path is saved only by `splitChainedCommands`; the embedded-command extractor `.*?` in q2/q3 has the same limit).
- Fix: add `(?s)` to the compiled expressions.

### C4 (Sec, M) Read deny/allow anchors `//`, `~/`, `./` not supported
- Upstream: `policy/user-deny.ts:matchPath` (DECISIONS V17): `Read(//abs/**)`, `Read(~/x/**)`, `Read(./x/**)` resolved against root/home/project; `*`/`?` never match `/`.
- cmgo: `internal/security/settings.go:209-237` `fileGlobToRegex` matches the glob literally against candidates (`readpath.go:46-60`: raw, project-resolved, realpath). A rule `Read(~/.ssh/**)` or `Read(//Users/me/secrets/**)` therefore never matches an absolute path. `CheckReadPath` (ctx_execute_file) is the only enforcement point for these rules inside cmgo.
- Why: `~/` and `//` are the documented Claude Code Read-rule forms. Also affects `readAllow` exceptions in the project-boundary check.
- Not determined: whether the hook-side Read routing also depends on these regexes (I did not read `internal/routing`); Claude Code itself enforces its own Read deny for the native Read tool.

### C5 (Sec, S) SSRF block list narrower than v2
- Upstream: v2.1/2.2 D-SSRF-RANGES-1, `sandbox/fetch.ts:26-32,179-190` (`PRIVATE_RANGES`, `embeddedIpv4`): also blocks 100.64.0.0/10 (shared space; Alibaba metadata 100.100.100.200), 198.18.0.0/15, 240.0.0.0/4, fec0::/10, IPv4-compatible ::/96, 64:ff9b:1::/48, and checks the IPv4 carried inside NAT64 64:ff9b::/96 and 6to4 2002::/16 addresses, on every hop. v2 also blocks RFC1918/loopback by default.
- cmgo: `internal/fetch/ip.go:17-40` `ClassifyIP` always blocks only 169.254/16, 0/8, >=224, `::`, fe80::/10, ff00::/8; private (127/10/172.16/192.168/::1/fc00::/7) only under `CMGO_FETCH_STRICT=1`. `64:ff9b::a9fe:a9fe` (IMDS via NAT64/DNS64) and `2002:a9fe:a9fe::` pass as public. 100.64/10 passes.
- Why: macOS on an IPv6-only/DNS64 network makes the NAT64 case reachable. Dial-time Control hook already exists, so the check is one function.
- Note: cmgo's non-strict default (allow private) matches v1.0.169; v2 flipped to deny. That is a policy choice (see D-section), not a bug.

### C6 (S) Fetch sends Go's default User-Agent
- Upstream: v2.1.11 D-1380-FETCH-UA-1 (#1380), `sandbox/fetch.ts baseHeaders`: `user-agent: context-mode/<ver> (+repo URL)` and `accept: */*` on every hop; non-2xx reply names the host: `Fetch failed: 403 from en.wikipedia.org. Fix: check the URL or proxy.`
- cmgo: `internal/fetch/fetch.go:68-91,127` clones `http.DefaultTransport`, builds `http.NewRequestWithContext` with no headers set, so the UA is `Go-http-client/1.1`; error is bare `HTTP %d`. The #1380 report (Wikipedia 403) is the case cmgo would hit; I did not test it live (network).
- Fix: set UA/Accept in `follow`, add host to the status error.

### C7 (S) ctx_execute_file symlink containment skips not-yet-existing paths
- Upstream: `tools/execute.ts:85-97 fileError` (D-M2-T10-5): nearest existing ancestor decides containment, realpath of that ancestor is compared by path components (`project/contain.ts isInside`).
- cmgo: `internal/security/readpath.go:77-93 isPathInsideProject`: realpath comparison only when both root and file exist. `proj/link/new.txt` where `link -> /outside` passes lexically. Low impact (a missing file cannot be read), but the same helper guards existing files via symlinked parents only through EvalSymlinks of the full path, which is fine; only the non-existing case differs.
- Also differs: v2 allows sibling git worktrees (`containmentRoot`, D-M1-T3-3, D-M2-R7-1) and host-granted roots (D-1398). cmgo confines to the single project dir. On Claude Code `/add-dir`/worktrees the model falls back to a full Read. That is M, optional (see B).

### C8 (S, low) Settings parse failure is fail-open with no opt-in fail-closed
- Upstream: `policy/user-deny.ts readUserDeny` returns null on an unreadable/unparseable settings file; `decide.ts:68` denies every PreToolUse when `CONTEXT_MODE_REQUIRE_SECURITY=1` (v1 #468), else treats as no rules. Also D-WIN-BOM-1 (BOM + CRLF made JSON.parse fail).
- cmgo: `settings.go:111-118` warns once and ignores the file (fail-open, as TS). Go `json.Unmarshal` fails on a UTF-8 BOM. No fail-closed switch.
- Why: a broken `settings.json` silently drops all deny rules. BOM is rare on macOS.

### C9 (S, only if observed) PYTHONUTF8
- v2 D-1417-UTF8-1 restores `PYTHONUTF8=1`; cmgo already sets it (`internal/executor/env.go:77`). No gap. Listed because the task named it.

---

## B. MISSING (v2 has, cmgo lacks)

### C10 (M) ctx_stats subagent rows under the host
- Upstream: v2.2.5 D-1437-STATS-ROW-1 (#1437): schema v8 `events.subagent`, "By agent" table shows each subagent type indented under its host; replaced Read/Grep/WebFetch calls write an `index` row so the saving is counted. v2.2.6 D-1440-CC-SUBAGENT-1 (#1440): schema v9 `events.call_id` = Claude Code `claudecode/toolUseId` from the MCP `_meta`; PostToolUse hook of an own ctx_* call that carries `agent_id` sets `subagent` on the server's row by call id (`tools/stats.ts`, `store/schema.ts:DDL_V8/V9`).
- cmgo: `internal/stats/report.go` + `store/stats.go`: `tool_stats` is keyed (server_id, tool, window) with no agent dimension; no `agent_id`/`agent_type` handling anywhere in `internal/` (grep empty). A subagent's ctx_* calls fold into the main-session numbers, and hook payload `agent_id` is not read.
- Why: Claude Code subagents are heavy ctx_* users; the stats headline over-attributes to the main session. Needs hook side too (hookcmd, another area).

### C11 (M) ctx_doctor depth
- Upstream D1..D10 (`docs/architecture/adr/0010-doctor-and-upgrade.md:41-51`): D5 hook round trip with a recorded fixture and cost bound (`ops/doctor-hook.ts`), D8 `integrity_check` plus the one allowed write, `ops/db-heal.ts` (`healLossless`: read-only open, `VACUUM INTO`, REINDEX, swap; else rename aside as .bak and recreate), D9 source/chunk counts incl. "empty index" (#1014), hook-errors.log tail (`DOCTOR_LOG_TAIL_BYTES`), D8 "newer schema" wording (D-1425-D8-NEWER-1: a DB from a newer build says which copy is older).
- cmgo: `internal/doctor/checks.go` only opens the store and reads `user_version` + FTS5 probe; hook check runs `<hook> version` (settings.go:35-39). No `PRAGMA integrity_check`, no heal, no hook-errors.log surfacing (the log is written by `hookcmd/hookcmd.go:149-160` but doctor never reads it), no end-to-end hook fire, no source/chunk counts.
- Why: the hook "always exit 0, errors to log" design means failures are invisible unless doctor reads the log. A corrupt cmgo.db has no recovery path (store.Open fails, every hook drops events).

### C12 (S-M) Row retention size cap
- Upstream: `store/cleanup.ts` 30 days idle plus a 500 MB per-project cap, oldest-accessed first (A-S2), counting source bytes and line-unit bytes; whole dead projects swept after 14 days with no live owner.
- cmgo: `store/store.go:282-330 CleanupIfDue`: age only (14 days sources, 48 h `bash:` sources, 7 d sessions), at most once per 24 h. No byte cap; a burst of big ctx_fetch_and_index/ctx_batch outputs can grow cmgo.db (and trigram index) for 14 days unbounded.
- Fix: add a size-cap pass in `CleanupIfDue`.

### C13 (M) Project identity
- Upstream: `project/resolve.ts`: project = git common dir (all worktrees of a repo share one store), else `realpath.native(dir)`; missing cwd walks to nearest existing parent (D-1409); key = sha256[:N].
- cmgo: `config/config.go:62-66`: `filepath.Abs` + lowercase on darwin, no `EvalSymlinks`, no git awareness. Same repo via a symlink, or `/tmp` vs `/private/tmp`, or a `claude --worktree` checkout, gets a different `project` and so a separate index/session memory; a subdirectory cwd with no `CLAUDE_PROJECT_DIR` splits too.
- Why it may not matter: Claude Code normally sets `CLAUDE_PROJECT_DIR`/cwd to the project root; the TS fork (the parity target) behaves the same. Decide per owner preference.

### C14 (M) ctx_execute_file allowed roots (host-granted + sibling worktrees)
- Upstream D-1398-HOST-ROOTS-1 (#1398), `project/contain.ts allowedRootOf`, `entries/server.ts` roots/list + `_meta`: `/add-dir`, `--add-dir`, `permissions.additionalDirectories` folders count as inside; also registered `git worktree` dirs.
- cmgo: single project dir (`readpath.go:19`). Out-of-root files need a manual `Read(...)` allow rule.

### C15 (S) FTS tokenizer `remove_diacritics 2`
- Upstream `store/schema.ts:30` `porter unicode61 remove_diacritics 2`; cmgo `store/store.go` migration 0: `porter unicode61` (default remove_diacritics=1). Differs only for a few characters; changing requires an FTS rebuild migration. Low value.

### C16 (S) Settings backup before install edits
- Upstream setup backs up each file and rolls back a failed step byte for byte (docs/install/claude-code.md "What setup changes"; `ops/atomic-file.ts`, `ops/host-write.ts`, `setup/engine.ts takeLock`, D-1429-LOCK-1).
- cmgo: `internal/install/install.go:221-239` writes atomically (tmp + rename, symlink resolved) but keeps no backup and has no lock. Low risk for a single owner; a copy of settings.json and ~/.claude.json before write is cheap.

### C17 (S, optional) Executor process hygiene
- Upstream `sandbox/kill.ts`: SIGTERM to the group, SIGKILL after 1 s; `sandbox/spawn.ts` D-1337 settles on `exit` + bounded pipe drain (250 ms idle / 2 s max) and reports `held`; D-R59-D5-DRAIN-1.
- cmgo `executor/run.go:97-176`: SIGKILL to the group immediately on timeout/cap/cancel, `WaitDelay 2s`, then SIGKILL of leftover group members after the child exits (so `sleep 600 & echo hi` returns promptly, background job is killed; same observable result as v2 but without the "background process held the pipes" note, `BACKGROUND_HOLD_NOTE`). No functional bug found; listed for completeness. `background:true` is the documented route to keep a process alive.

---

## C. CHANGED (both have it, behavior differs)

### C18 Data/layout
- v2: one DB per project `<dataRoot>/projects/<key>/context.db`, owner pid files, `CONTEXT_MODE_DATA_DIR` (D-DATA-DIR-ENV-1); schema v9 (events, sources w/ session/worktree/agent/kind/accessed_ts, chunks+title, chunks_tri contentless trigram, line_units). cmgo: one `$CMGO_DIR/cmgo.db`, `project` column, `chunks` + `chunks_trigram`, `session_events`, `tool_stats`. Not a gap by itself; the single-DB design is the cmgo goal.

### C19 ctx_stats text
- v2 D-STATS-REPORT-1: summary line + markdown table + `text` report (Without/With bars, per-tool, per-agent, token estimate bytes/4), ctx_stats calls not counted. cmgo: its own plain text, spec-defined (`stats/report.go`). Parity with v2 not needed unless the owner wants the richer layout.

### C20 Executor env
- v2 `sandbox/env.ts`: strips only NODE_* `_OPTIONS`/NODE_V8_COVERAGE/BUN_/DENO_ and sets `PYTHONUTF8=1`. cmgo `executor/env.go`: the large v1.0.169 deny-list (shell, python, ruby, perl, go, rust, php, R, dotnet, dyld, git...) + TMPDIR/LANG/NO_COLOR/SSL_CERT_FILE. cmgo is stricter; keep.

### C21 Runtime lookup / languages
- v2 `EXEC_LANGUAGES` = shell, powershell, javascript, typescript, python, "any PATH runtime"; node only for JS/TS. cmgo: 12 fixed languages, bun preferred for JS/TS (`executor/runtime.go:62-76`), cached per process. Tool-surface area; noted only.

### C22 Fetch proxy and policy
- v2 honors HTTP(S)_PROXY and checks the target, not the proxy (D-1403); detects Fake-IP DNS (198.18/15 pool, D-SSRF-FAKEIP-1). cmgo sets `tr.Proxy = nil` (`fetch.go:70`): works direct only; behind a corporate/Docker proxy fetch fails. Fake-IP is moot in cmgo because 198.18/15 is not blocked there. Low priority for a single macOS user.

### C23 Skills
- v2 ships 3 skills (ctx-doctor, ctx-stats, ctx-upgrade; `disable-model-invocation: true`, stats shown inside a code block). cmgo installs 5 (adds ctx-purge, ctx-search). cmgo superset; nothing to do. Not checked: whether cmgo's skills set `disable-model-invocation`.

---

## D. V2 DROPPED WHAT CMGO HAS (do not port back from v2; keep cmgo)

- Statusline (`cmgo-hook statusline`, `internal/stats/statusline.go`): no statusline code in v2.
- Bash result compaction at PostToolUse (`bash:<tool_use_id>` sources, 48 h retention): v2 replaces with the shape/replace path (`index/shape.ts`, REPLACE_* constants); different mechanism.
- PreCompact / Stop / PostToolUseFailure capture: v2's Claude Code hooks are SessionStart, UserPromptSubmit, PreToolUse, PostToolUse (docs/install/claude-code.md). (I did not inspect `hooks/` directory contents; it has no claude-code.json in the clone, the hook list comes from the doc. Hook surface belongs to another report.)
- Big env deny-list in sandbox (C20), `ctx_purge` skill, `ctx_search` skill, Python read counters (`CMGO_PY_COUNTERS`), `import` from TS data, the no-cgo single-binary footprint goals.
- v2 itself removed turndown/domino (D-HTML-READABLE-1, `index/html-text.ts`); cmgo's HTML-to-Markdown stays.

---

## E. Not applicable (checked, no action)

Windows items (D-VT-WINBASH-1, D-1373-STAT-1, D-WIN-BOM-1, D-WCODEX6-PATHQ-1, D-1385-NOLINK, D-NO-TRUNCATE-1 as Windows timing), all non-Claude hosts (OpenCode, Pi, Codex, Gemini, Copilot, VS Code, Kiro, ZCode, OMP), plugin-cache/profile copy fixes (D-R49-CC-PROFILE-1, D-1434; cmgo is a binary, not a plugin copy), v1-leftover detection (D-1383), line-unit recall bugs (D-UNITS-BOUND-1, D-1401, D-1394: cmgo has no line_units), search reply sizing (D-SEARCH-*; tool surface, other report), DENY-LINEAR-1 (RE2 is linear), D-DENY-SHELL-LANG-1 (cmgo has only `shell`).

---

## Could not determine

- Live behavior: nothing was run. C2/C3/C4/C6 are from code reading; confirm with a throwaway unit test before fixing.
- Whether the hook-side Read routing (`internal/routing`) reuses the C4 glob code; whether `cmgo-hook` applies C1 itself or only the MCP server does.
- Real impact of ncruces close-time checkpoint (D-NO-TRUNCATE-1) on hook latency on macOS.
- Upstream `hooks/` dir content for Claude Code (hook list taken from docs only).
- Whether Claude Code's managed-settings deny rules (/Library/Application Support/ClaudeCode) are read by either implementation: neither reads them (v2 `denyFiles` and cmgo `settingsPaths` list project local, project, user only).
