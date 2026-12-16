# Facts 7b: T5, `permissions.ask` for ctx_execute / ctx_batch (#1465)

Read-only fact sheet. Upstream paths are `U:<path>:<line>` at tag v2.2.20 unless a rev is named. cmgo paths are repo-relative, branch `subagent-compact`. Delta row: `delta.md` T5.

## A. Upstream

Commits: `c54ea63f` (red test) then `35a67328` (fix, #1465, 2026-12-08, 12 files, +44/-15). Later `f313d325` (#1470, same day) changed the same code; v2.2.20 has both. Everything below is v2.2.20 unless marked "35a67328".

### A1. How rules are read

- `U:src/core/policy/user-deny.ts:30-38` `denyFiles`: only agent `claude-code`; others get `[]`. Order: project `.claude/settings.local.json`, project `.claude/settings.json`, then user `<CLAUDE_CONFIG_DIR or ~/.claude>/settings.json`.
```ts
const project = [join(projectDir, CLAUDE_DIR, LOCAL_SETTINGS), join(projectDir, CLAUDE_DIR, SETTINGS)];
return userDir === null ? project : [...project, join(userDir, SETTINGS)];
```
- Managed settings (`/Library/Application Support/ClaudeCode/managed-settings.json`) and `~/.claude/settings.local.json` are NOT read. `permissions.allow` is NOT read at all.
- `readUserRules` (`:84-88`) returns `{deny, ask}` or `null`; both lists are plain concatenation across files in the order above (no dedupe, no per-file precedence). `projectDir` passed from dispatch is `project.worktree` (`U:src/core/hooks/dispatch.ts:369`).
- `readOne` (`:46-66`): file absent = skip; read error other than ENOENT, bad JSON, non-object, `permissions` not an object, or a `deny`/`ask` that is not an all-string array = `bad`. `ruleList` (`:69-72`): absent = `[]`.
- #1470 (`readAll`, `:95-110`): a `bad` file is skipped and named; `null` only when at least one file is bad and none parsed. `null` -> `decide` denies everything under `REQUIRE_SECURITY_ENV=1`, else stderr warning and `rules=[]` (`decide.ts:76-80`).
- At 35a67328 (before #1470) any bad file made `readUserRules` return `null` (`for ... if (r.kind === "bad") return null`).
- Entry shape: `parsePattern` (`:189-194`): text before first `(`, ends with `)`, non-empty glob. Only `Bash(...)` and `Read(...)` (ctx_execute `file`) are used; other tools' entries and bare names are skipped.

### A2. How a ctx_execute / ctx_batch call is matched

Same function for deny and ask: `U:src/core/policy/decide.ts:128-159` `userDenyHit(canonical, input, cwd, rules)`. `rules.length === 0` returns null at once.
```ts
if (canonical === CTX_EXECUTE) {
  const file = str(input.file);
  const byFile = file === undefined || file === "" ? null : readRule(file);   // Read(...) rules vs resolve(cwd,file)
  if (byFile !== null) return byFile;
  const code = str(input.code);
  if (code === undefined) return null;
  return isShellLanguage(input.language) ? shellHit(code, rules) : codeTextHit(code, rules);
}
if (canonical === CTX_BATCH && Array.isArray(input.commands)) {
  for (const c of input.commands) { const h = typeof c === "string" ? shellHit(c, rules) : null; if (h !== null) return h; }
}
```
- Text matched: `input.code` (whole), `input.file` (path, Read rules), each `input.commands[]` string (ctx_batch commands are `z.array(z.string().min(1))`, `U:src/core/tools/batch.ts:26`). `intent`, `queries`, `timeoutMs` are not matched. There is no `ctx_execute_file` in v2.2.20 (`TOOL_ORDER` has `ctx_execute` with a `file` field, `constants.ts:5`).
- Shell languages (`decide.ts:161-169`): `shell`, or base name (any case, path and `.exe` stripped) in `SHELL_FAMILY = sh bash zsh dash ksh fish` (`constants.ts:216`). Every other language goes to `codeTextHit`.
- `shellHit` (`:175-185`): (1) whole text vs every Bash rule (`matchesAnyDenyPattern`); (2) `parseShell(cmd)`; on a parse error `couldMatchRule` = a rule that could match from offset 0 or after any of `;&|(` backtick, LF, CR (`COMMAND_STARTS`, `:45`); (3) else for each `unwrap(parsed.commands)` segment: argv joined by space, then `c.raw`, then `inlineCodeHit`.
- Splitting: `lexer.ts` OPS `&& || ;; |& ; | & ( )` plus unquoted LF/CR as `;`; quoted text is never a command; `unwrap.ts` strips sudo, env, time, nice, timeout, command, xargs, rtk, `bash -c`/`sh -c`, `$( )`, backticks, `<( )`, `>( )`.
- `inlineCodeHit` (`:188-200`): `python*/py -c`, `node/bun -e --eval -p --print`, `ruby -e`, `perl -e -E`, `php -r`, `pwsh/powershell -c -command`: the next arg goes to `codeTextHit`.
- `codeTextHit` (`user-deny.ts:280-295`): a rule matches code text at any "word start": offset 0 or after a char that is not letter, digit, `_ - . $` or non-ASCII (`isCodeWord`, `:253`). `cmd:*` ends at text end or any non-word char; other globs end at text end or a char that is neither word char nor space/tab. Runtime-built commands are out of reach (stated in the doc comment `:273-279`).
- Glob semantics (`:196-244`, `matchStarts`): command mode `*` = any run incl newline, `?` = one char, anchored at both ends; trailing `:*` = head then text end or whitespace (`PREFIX_RULE`, `:18`); a trailing ` *` is NOT special (so `Bash(git push *)` needs the space). Case-sensitive. Linear-time DP, no regex. `literalsPresent` fast-no.
- At 35a67328 (before #1433/#1470 shape) the ctx_execute non-shell case was already "whole code, from char 0" (D-1433-DENY-CODE-1); #1470 widened it to any word start.

### A3. Decision order and reply

`U:src/core/policy/decide.ts:74-87`:
```ts
const hit = userDenyHit(canonical, input, ev.cwd, rules);
if (hit !== null) return deny(USER_DENY_REASON_PREFIX + hit);
// D-1465-CC-ASK-1: ask rules after deny, same matcher; ctx_execute and ctx_batch only (the host asks for its own tools).
if (canonical === CTX_EXECUTE || canonical === CTX_BATCH) {
  const askHit = userDenyHit(canonical, input, ev.cwd, userAsk);
  if (askHit !== null) return { kind: "ask", reason: USER_ASK_REASON_PREFIX + askHit };
}
```
- Order: user deny (every tool) > user ask (ctx_execute / ctx_batch only) > WebFetch/Bash/Read steps. Deny beats ask. Allow rules are never read, so allow cannot override ask. First matching rule (file order, then list order) names the pattern.
- Ask is not subagent-aware: dispatch only rewrites `deny` for subagents (`dispatch.ts:373`); `ask` passes through.
- Reason text, `U:src/core/contracts/constants.ts:328-329`:
```ts
export const USER_DENY_REASON_PREFIX = "Blocked by security policy: matches deny pattern "; // + pattern
export const USER_ASK_REASON_PREFIX = "context-mode: this call matches your ask rule ";     // + pattern
```
  `pattern` is the raw settings entry, e.g. `Bash(git push:*)`. No trailing period.
- Claude Code reply, `U:src/adapters/claude-code.ts:230-231` (`encodeClaudeShape`, `out()` at `:224-227`):
```ts
case "ask": // D-1465-CC-ASK-1: Claude Code shows its own ask prompt
  return out({ permissionDecision: "ask", permissionDecisionReason: d.reason });
```
  Output JSON: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"context-mode: this call matches your ask rule Bash(rm:*)"}}`, exit 0.
- Other hosts (copilot-cli, gemini, kiro, opencode, pi) treat `ask` as `allow` (35a67328 adapters diff).

### A4. Hook event and matcher

- Event PreToolUse, tool name `mcp__plugin_context-mode_context-mode__ctx_execute` / `..._ctx_batch` (plugin prefix `TOOL_NAME_PREFIX`, `U:src/adapters/claude-code.ts:6`); `canonicalName` strips it to `ctx_execute` / `ctx_batch` (`:26`).
- Upstream already had the matcher before 35a67328. `U:plugins/claude-code/hooks/claude-code.json` (PreToolUse), same at `35a67328^`:
```json
"matcher": "^(Bash|PowerShell|Read|Grep|WebFetch|Write|Edit|NotebookEdit|mcp__plugin_context-mode_context-mode__ctx_.*)$"
```
  So 35a67328 changed no hook registration; it only added the ask step in `decide`.
- Upstream reads the rules on every PreToolUse call: `dispatch.ts:369-371` `const rules = readUserRules(project.worktree, ev.agent, env); ... decide(ev, row, userDeny, project, rules === null ? [] : rules.ask)`. No cache across calls (one `node` process per hook).

### A5. Upstream tests

- `c54ea63f`, `tests/0008-enforcement.test.mjs` (now `:1463-1481` at v2.2.20), test `D-ASK-1 (#1465): an ask rule gives permissionDecision ask; deny wins over ask; no rule stays allow`. Drives `handleHook("claude-code", {PreToolUse, tool_name: MCP+tool, tool_input})` with a scratch HOME and project, for `ctx_execute {language:"shell", code:"rm -rf /tmp/x"}` and `ctx_batch {commands:["ls","rm -rf /tmp/x"]}`. Per tool it asserts:
  - `{ask:["Bash(rm:*)"]}` -> `permissionDecision` `ask`
  - `{deny:["Bash(rm:*)"], ask:["Bash(rm:*)"]}` -> `deny`
  - no settings file -> allow (empty stdout)
  - `{ask:["Bash(curl:*)"]}` -> allow
  It does not assert the reason text.
- v2.2.20 `:1486-1490` (from #1470 or #1465 follow-up): `readUserRules` merge test: project `settings.json` + user `settings.json` give `deny: ["Bash(sudo *)","Bash(rm:*)"]`, `ask: ["Bash(npm publish:*)","Bash(git push:*)"]` (project first).
- v2.2.20 `:1503-1535` (#1470): real hook, deny and ask apply past a bad `settings.local.json`; cases `a-shell-push`, `a-batch-push`, `b-js-push` (`execSync`), `b-py-push` (`os.system`), `b-file-push` (with `file:`), `b-batch-py` (`python3 -c "..."`), each expecting `ask`.
- DEVIATIONS row `D-1465-CC-ASK-1` in `docs/architecture/DEVIATIONS.md` (added by 35a67328); D-1470-SETTINGS-SKIP-1 and D-1470-CODE-TEXT-1 at `:390-391`.

## B. cmgo today

### B1. internal/security

- Files and order, `internal/security/settings.go:88-99` `settingsPaths`: `<project>/.claude/settings.local.json`, `<project>/.claude/settings.json`, `<claudeDir>/settings.json`. Constructors `NewPolicy(projectDir, home)` `:66` (claudeDir = home/.claude) and `NewPolicyDir(projectDir, claudeDir)` `:78`; both callers use `NewPolicyDir` (`cmd/cmgo/serve.go:87`, `internal/hookcmd/hookcmd.go:227`). No managed settings.
- Parse, `:144-193` `parseSettingsFile`: BOM stripped; keeps `permissions.deny` Bash+Read, `permissions.allow` Bash+Read, and `permissions.ask` **Bash only** (`:187-191`). So `ask` IS parsed already (`fileRules.bashAsk`, `:41`), but `Read(...)` ask entries are dropped. A file that fails JSON is skipped with a stderr warning, others still apply (`:106-134`, fail-open); a shape error (e.g. `deny` not array) is tolerated per list (`stringsOf`). Cache keyed by mtime+size per `Policy`, which is per process.
- Matcher `:207-229` `globToRegex`: case-insensitive on darwin (`(?is)`); `:*` suffix = `^head(\s.*)?$`; a trailing ` *` also matches the bare head when the head has no `*` (`^head( .*)?$`); other `*` = `.*` (newlines too); `?` literal; anchored whole string.
- `command.go:14-30` `CheckCommand` (deny only): `collectCommandElements(cmd)` (`:176`; split on `&& || ; | &`, newlines outside quotes/backticks/`$()`, plus nested subshells, `splitChainedCommands` `:44`) each element vs each file's `bashDeny`, first match wins, returns the raw entry.
- `evaluate.go:7-30` `EvaluateCommand` (used only by the Bash route): deny anywhere first; then per file in order: any element matching an ask rule returns `("ask", pattern)`; if every element is allowed returns `("allow", ...)` for that file; end of all files returns `("ask", "")` (default ask, no pattern).
```go
for _, r := range rules {
    allAllowed, allowPat := len(els) > 0, ""
    for _, el := range els { if pat := firstMatch(r.bashAsk, el); pat != "" { return "ask", pat } ... }
    if allAllowed { return "allow", allowPat }
}
```
  Consequence: an `allow` covering all elements in an earlier file (e.g. project `settings.local.json`) returns before a later file's `ask` is looked at. Upstream has no such rule (allow is not read).
- `embedded.go:101-126` `CheckCode`/`CheckCodeMatch(language, code)`: `language == "shell"` -> `CheckCommand(code)`; otherwise `extractShellCommands(code, language)` (regex for `os.system`, `subprocess.*`, `exec/spawn`, `system()`, backticks, `exec.Command`, `shell_exec`/`passthru`/`proc_open`, `Command::new`; `embedded.go:17-90`) each vs deny. Not whole-code text. Decision Q29/C1: whole-code matching dropped, `docs/superpowers/specs/2026-12-04-cmgo-upstream-security-design.md:33`.
- Languages (`internal/executor/runtime.go:14-37`): javascript, typescript, python, shell, ruby, go, rust, php, perl, r, elixir, csharp. Only `shell` is the shell language (schema enum, `internal/mcpserver/execute.go:36`); no `bash`/`sh`.

### B2. Server-side checks (deny only)

- `internal/mcpserver/execute.go:90-107`: `file` goes through `d.checkPath` (Read deny + roots; may return an MCP input-request "ask" for host roots, `:93-94`); then `denyCode(d, lang, code)` (`:105`, `:142-152`): `CheckCodeMatch` -> reply `security.BlockedMessage(pattern)` = `Command blocked by security policy: matches deny pattern <pattern>` (`command.go:7`) or `EmbeddedBlockedMessage(cmd, pattern)` = `Command blocked by security policy: embedded shell command "<cmd>" matches deny pattern <pattern>` (`embedded.go:94`), `isError=true`.
- `internal/mcpserver/batch.go:65-69`: each of `commands` through `Policy.CheckCommand(c)`; first blocked -> `reply(security.BlockedMessage(pattern), true)` before anything runs. `batch` commands are `[]string` (`:29`, `kindStrings`).
- No ask logic server-side; MCP has no per-call ask channel except the roots input request.

### B3. internal/routing

- `route.go:43-65` `Route(toolName, toolInput, subagent, d)`: cases `Bash`, `WebFetch`, `Agent`; anything else `Decision{}` (passthrough). No case for `mcp__cmgo__ctx_execute` / `ctx_batch` (doc comment `:39-42`: "no ctx_* or external-MCP branches"). `ToolPrefix = "mcp__cmgo__"` (`internal/routing/text.go:7`).
- Ask already exists for Bash, `route.go:89-98`:
```go
switch decision, pattern := d.Policy.EvaluateCommand(command); {
case decision == "deny":
    return Decision{Action: "deny", Reason: "Blocked by security policy: matches deny pattern " + pattern}
case decision == "ask" && pattern != "":
    return Decision{Action: "ask"}
}
```
  So the explicit-ask-rule-only behaviour and the deny reason equal upstream's `USER_DENY_REASON_PREFIX` text (`route_test.go:19,131-132`, `golden_test.go:116`).
- `format.go:37-39`: `case "ask": out.PermissionDecision = "ask"`; `PermissionDecisionReason` is `omitempty` and only set on the deny path (`:34-35`), so cmgo's ask carries NO reason (`format_test.go:25-26`: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask"}}`). `Events` (`:77-86`) records nothing for ask (only redirects and deny/modify-as-deny).
- Input access: `hookio.Object` has `String`, `Bool`, `Object`, `Get(key) json.RawMessage` (`internal/hookio/object.go:62-98`); no string-array accessor, so `commands` needs `json.Unmarshal(Get("commands"))`.

### B4. Install matcher and every pin

- `internal/install/hooks.go:19-29` `HookEvents` (event, arg, matcher): `{"PreToolUse","pretooluse","Bash|WebFetch|Agent"}` first; Post/PostFailure `postMatcher` (`:10`); UserPromptSubmit/SessionStart/Stop/PreCompact `""`; then two `CallAgentMatcher = "mcp__cmgo__.*"` rows (`:14`).
- `addHooks` (`:173-202`) appends one matcher entry per row; `Install` (`install.go:31-58`) does `stripHooks` (by command shape, not matcher) then `addHooks`, so a changed matcher takes effect only on the next `cmgo install` (owner-run per CLAUDE.md). A second PreToolUse row works mechanically (PostToolUse already has two).
- Tests/pins to update if the matcher list changes:
  - `internal/install/hooks_test.go:25-45` `TestHookEvents` (full want list, row 0 `Bash|WebFetch|Agent`) and `:49-53` `TestPreToolUseMatcher`.
  - `internal/install/status.go:28-45` `Inspect` loops `HookEvents`; non-CallAgent rows go to `Events`, matched by command arg and NOT by matcher (`ownBinary` `:60-80` only separates `== CallAgentMatcher`). A new second PreToolUse row with another matcher would append `"PreToolUse"` to `Events` twice and make `checkHooks` count `n` one higher; an extended single matcher string changes neither.
  - `internal/doctor/settings.go:59-90` `checkHooks` (`[OK] Hooks: n/n events registered`; skips only `CallAgentMatcher` rows). It never compares the PreToolUse matcher text, so doctor cannot see an old-matcher install. Tests: `internal/doctor/settings_test.go`, `roundtrip_test.go`, `internal/install/status_test.go:75-80` (`TestInspectTellsMatchersApart`), `install_test.go` (matchers `Bash`, `""`, `:461`), `cmd/cmgo/install_test.go`, `cmd/cmgo/doctor_test.go`, `cmd/cmgo/hook_exec_test.go:127` `TestBinaryHookEvents`, `internal/mcpserver/doctor_test.go`. Only `hooks_test.go` hard-codes the matcher strings (grep `Bash|WebFetch|Agent` over code).
  - Goldens: `testdata/golden/hooks-pretooluse.json` cases 25, 26, 28, 29, 30 (TS tools `ctx_execute`, `ctx_execute_file`, `ctx_batch_execute`; cmgo expects empty output) are known diffs, `testdata/golden/HOOKS-KNOWN-DIFFS.md:23-27`, mirrored in `internal/routing/golden_test.go:63-81` (`ctxMatcher` rows 25, 26, 28, 29, 30, want `""`). Case 25 is `ctx_execute {shell, "ls"}` (TS output `updatedInput` with `cwd`), case 26 `sudo ls` (TS deny text `Blocked by security policy: shell code matches deny pattern Bash(sudo *)`), 29/30 use the TS name `ctx_batch_execute`, which cmgo never sees. "A test fails if a listed difference goes away" (CLAUDE.md), so a new route case changes rows 26 (and maybe 25) and needs new known-diff text; the test settings (`golden_test.go:115-116`) already hold deny `Bash(sudo *)`, `Read(**/.env)`, ask `Bash(git push:*)`, allow `Bash(curl:*)`.
  - Prior decision to reverse: `docs/superpowers/specs/2026-10-21-cmgo-hooks-design.md:173,180` (matchers for ctx_execute/ctx_batch not registered; "ask rules are not" enforced by serve).
  - Other docs naming the matcher: `docs/superpowers/plans/2026-12-04-cmgo-upstream-surface-2a.md:534-550`, `research/2026-12-04-upstream-v2/pr4-facts-cmgo.md:130`; CLAUDE.md "Hooks" paragraph does not name the PreToolUse matcher.

### B5. tool_input fields

- `hookcmd.go:207-237` `preToolUse`: `tool_name` string, `tool_input` object (empty object if absent), `subagent = agent_id or agent_type non-null`, `cwd`. Tool name arrives as `mcp__cmgo__ctx_execute` / `mcp__cmgo__ctx_batch` (server name `cmgo`).
- ctx_execute input (`internal/mcpserver/execute.go:35-44`): `language` (enum), `code` (required), `file`, `intent`, `timeoutMs`, `background`, `summary`. ctx_batch (`batch.go:29-30`): `commands` (array of non-empty strings), `queries` (array of strings). No `commands[].command`.

### B6. Latency of the passthrough

- `preToolUse` builds `security.NewPolicyDir(...)` on every call (`hookcmd.go:227`, no I/O at construction). `Route` touches the policy only inside `routeBash` (`route.go:91-99`); `WebFetch`, `Agent` and unknown tools never read settings. Each Bash call therefore costs up to 3 `os.Stat` plus a parse of each existing settings file (cache is per process, so none across hook runs; `settings.go:106-134`).
- `insertEvents` opens no store when there are no events (`hookcmd.go:182-185`); an `ask` adds no event today. A ctx_* case would add the same up-to-3 stats + parses per ctx_execute/ctx_batch call (about the cost a Bash call pays now), and `ask` or passthrough still opens no store. Owner's `~/.claude/settings.json` (read-only look): `permissions` has 16 allow and 11 deny entries (9 Bash, 1 Read, 1 mcp), no `ask` list, `defaultMode` "auto"; no managed-settings file at `/Library/Application Support/ClaudeCode`.
- Bench: `bench/hook-latency.py` p95 <= 10 ms (CLAUDE.md); not run for this sheet.

## C. Open questions for the spec

| # | Question | Facts that bear on it |
|---|---|---|
| 1 | Where does the check live: PreToolUse route case only, or also keep/replace the server-side check? | cmgo serve already denies (B2). Upstream does deny and ask in the hook (A3). Ask is only possible in the hook. |
| 2 | Match deny too in the hook (upstream) or ask only? | Upstream: hook denies first (A3). cmgo Bash route does both (B3). Hook deny on ctx_* duplicates the server reply but would change goldens 26 and the reason text (`Blocked by security policy: matches deny pattern ...` vs the server's `Command blocked by ...`). |
| 3 | Which languages count as shell for `ctx_execute`? | cmgo enum has only `shell` (B1); upstream also sh/bash/zsh/dash/ksh/fish (A2) which cmgo cannot receive. |
| 4 | Non-shell code: embedded-command regex (cmgo deny today) or code-text any-word-start (upstream #1470)? | Q29 dropped whole-code match for deny (B1). Ask with a prompt is cheaper on a false positive than deny. Using the deny extractor misses `print('git push')` style text that upstream asks for. |
| 5 | `ctx_batch`: each command via the Bash matcher (splitting `&&`, `;`, `\|`, subshells)? | Upstream does (A2); cmgo `collectCommandElements` already splits and nests (B1). Commands are plain strings in both. |
| 6 | Reuse `EvaluateCommand` (allow-aware, default ask) or a new ask-only function over `bashAsk`? | `EvaluateCommand` lets an earlier file's allow beat a later file's ask, and returns default `ask` with no pattern (B1). Upstream ignores allow. Owner has 16 allow rules and no ask list (B6). |
| 7 | Glob semantics: cmgo `globToRegex` (case-insensitive on darwin, ` *` matches bare head) vs upstream (case-sensitive, ` *` needs the space)? | B1 vs A2. Using cmgo's keeps ask and deny consistent with Bash today. |
| 8 | `Read(...)` ask rules for `ctx_execute` `file`: parse and apply? | Upstream applies them via `userDenyHit` (A2). cmgo drops Read ask entries (`settings.go:187-191`) and `file` already has `checkPath`. |
| 9 | Reason text: upstream `context-mode: this call matches your ask rule <pattern>` or cmgo's own, or none (cmgo Bash ask has no reason, `format.go:37-39`)? | Delta T5 says reason text would be cmgo's own. `Format` needs a reason field on ask if one is wanted. |
| 10 | Matcher change: extend `Bash\|WebFetch\|Agent` with `mcp__cmgo__ctx_execute\|mcp__cmgo__ctx_batch` (one row) or add a second PreToolUse row? | Second row touches `Inspect`/`checkHooks` counting (B4). One row changes only `hooks_test.go` (and doctor cannot detect old installs either way). |
| 11 | Doctor: warn when the PreToolUse entry lacks the ctx_* matcher? | `checkHooks` never compares the PreToolUse matcher (B4). Live install needs `cmgo install` (owner-run) after the change; until then ask rules stay unenforced. |
| 12 | Subagent calls: ask the user, pass through, or deny? | Upstream passes `ask` through for subagents (A3). cmgo `Route` has `subagent` (B3); the PostToolUse side already treats subagent ctx_* calls specially. |
| 13 | Owner has `defaultMode: auto` and no ask rules (B6). Does `ask` from a hook still prompt in auto mode, and is that the intended result? | Not verified here; Claude Code behaviour, not in either repo. |
| 14 | Settings files: add managed settings or `~/.claude/settings.local.json`? | Neither upstream nor cmgo reads them (A1, B1). Likely out of scope; confirm. |
| 15 | Goldens and known-diff rows: how to record the change for `pretooluse:25,26,28,29,30` (and cases for new ask/deny behaviours)? | B4. `TestGoldenPreToolUse` fails when a known diff disappears; TS case names `ctx_execute_file` / `ctx_batch_execute` have no cmgo equivalent. |
| 16 | Hook latency budget for a ctx_* passthrough (up to 3 stat+parse per call). | B6. Could skip the policy read when `tool_input` has no text to match; p95 <= 10 ms bench. |
