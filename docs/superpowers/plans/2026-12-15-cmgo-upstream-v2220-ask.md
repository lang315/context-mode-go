# cmgo PR 7b: `permissions.ask` for ctx_execute and ctx_batch Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The PreToolUse hook asks the user before a ctx_execute or ctx_batch call that matches a `Bash(...)` `permissions.ask` rule.

**Architecture:** `internal/security` gains an ask-only lookup. `routing.Route` gains ctx_execute/ctx_batch cases that pass deny hits through to the server and return `ask` with a reason. `install` widens the PreToolUse matcher, and doctor warns when the installed matcher is older.

**Tech Stack:** Go 1.27.

**Spec:** `docs/superpowers/specs/2026-12-15-cmgo-upstream-v2220-ask-design.md` (read all of it). Facts: `docs/superpowers/research/2026-12-15-upstream-v2.2.20/facts-7b.md`.

The owner approved this plan on 2026-12-15 (Q203).

## Global Constraints

- Work in your own worktree on branch `upstream-v2220-ask` (base: `subagent-compact`, PR #31). Do not push.
- Reason text, exact: `cmgo: this call matches your ask rule ` + the full rule (e.g. `Bash(git push *)`).
- New matcher, exact: `Bash|WebFetch|Agent|mcp__cmgo__ctx_execute|mcp__cmgo__ctx_batch`.
- Doctor text, exact: `[WARN] Hooks: <events joined by ", "> matcher out of date — fix: cmgo install` (the dash is U+2014, as the other doctor lines).
- Allow rules are never read for ctx_*. Bash route behavior and output unchanged.
- `cmd/cmgo-hook` must not import `mcpserver`, `executor`, `fetch` or `walk`: use `ToolPrefix` and the literal `"shell"`; do not import `executor` or `mcpserver` for language or tool names.
- No golden file changes (spec §7). No migration.
- cmgo is installed live: run binaries only with `CMGO_DIR`, `HOME` and `CLAUDE_CONFIG_DIR` in scratch. No `go install`, `cmgo install`, npm, node or `claude`. Never touch `~/.claude`.
- Commits in English, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Import grouping: stdlib, blank line, module imports. Do not edit CLAUDE.md, the spec or this plan.

## Review Focus

1. A ctx_execute whose code hits both a deny and an ask rule: passthrough, no prompt (the server blocks). Test: `TestRouteCtxAsk` row "deny and ask" (Task 2).
2. A ctx_batch whose first command hits ask and second hits deny: passthrough. Test: `TestRouteCtxAsk` row "batch deny later" (Task 2).
3. Malformed `tool_input` (`code` a number, `commands` a string or holding a number, `commands` empty): passthrough, no panic. Test: `TestRouteCtxAsk` rows "bad input" (Task 2).
4. An `allow` rule in an earlier file (project `settings.local.json`) covering the command, plus the ask rule in a later file: still ask. Test: `TestAskCommandIgnoresAllow` (Task 1).
5. An install with the old matcher: doctor WARN; a fresh install: OK. Test: `TestCheckHooksStaleMatcher` (Task 3).
6. The Bash route's ask keeps no reason. Test: `TestRouteBashSecurity` "ask" row, which checks the reason once `check` compares it (Task 2).

---

### Task 1: Ask-only lookup (spec §2)

**Files:**
- Modify: `internal/security/evaluate.go` (or a new `internal/security/ask.go`)
- Test: `internal/security/ask_test.go`

**Interfaces:**
- Produces:
  - `func (p *Policy) AskCommand(cmd string) (pattern string)`: "" when no ask rule matches;
  - `func (p *Policy) AskCode(language, code string) (pattern string)`: `language == "shell"` gives `AskCommand(code)`; else the first non-empty `AskCommand(c)` over `extractShellCommands(code, language)`.

- [ ] **Step 1: Write the failing tests** (settings written to a temp project, `NewPolicyDir(proj, claudeDir)`, as `command_test.go` does). Rules: project `settings.json` ask `["Bash(git push *)", "Bash(gh pr merge:*)"]`, deny `["Bash(sudo *)"]`.
  - `TestAskCommand`:
    - `git push origin main` gives `Bash(git push *)`;
    - `git push` gives `Bash(git push *)` (bare head);
    - `echo ok && git push` gives `Bash(git push *)`;
    - `echo $(gh pr merge 5)` gives `Bash(gh pr merge:*)`;
    - `GIT PUSH x` gives `Bash(git push *)` (darwin fold; skip the row off darwin as `TestCheckCommandDarwinCaseFolding` does);
    - `git pull`, `sudo ls` and `""` give `""`.
  - `TestAskCommandFileOrder`: ask in `<claudeDir>/settings.json` only still matches.
  - `TestAskCommandIgnoresAllow`: project `settings.local.json` allow `["Bash(git push *)"]` plus project `settings.json` ask `["Bash(git push *)"]` gives the ask pattern (spec §1, Q195).
  - `TestAskCode`:
    - shell `git push` gives the pattern;
    - python `import subprocess\nsubprocess.run("git push", shell=True)` gives it;
    - python `print('git push')` gives `""`;
    - javascript `require('child_process').execSync('git push')` gives it.
  - nil `*Policy`: both return `""`. `CheckCommand` has no nil guard (it panics on `p.mu`), so add `if p == nil { return "" }` to both new methods.
- [ ] **Step 2: Run** `go test ./internal/security -run 'TestAsk' -count=1`. Expected: FAIL (`AskCommand undefined`).
- [ ] **Step 3: Implement.** Loop order as `matchCommand` (elements outer, files inner), over `r.bashAsk` with the existing `firstMatch`.
- [ ] **Step 4: Run** `go test ./internal/security -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(security): ask-only lookup for commands and code`.

### Task 2: Route ctx_execute and ctx_batch (spec §1, §3)

**Files:**
- Modify: `internal/routing/route.go` (`Route`, its doc comment saying there are no ctx_* branches), `internal/routing/format.go` (`Format`)
- Test: `internal/routing/route_test.go`, `internal/routing/format_test.go`, `internal/hookcmd` (one end-to-end test), `testdata/golden/HOOKS-KNOWN-DIFFS.md` (one sentence per row 25, 26, 28, 29, 30, spec §7) and the matching `ctxMatcher` reason text in `internal/routing/golden_test.go:64` (it says these "are not PreToolUse matchers")

**Interfaces:**
- Consumes: `AskCommand`, `AskCode` (Task 1); existing `CheckCodeMatch`, `CheckCommand`.
- Produces: `const AskReasonPrefix = "cmgo: this call matches your ask rule "` in `internal/routing`.

- [ ] **Step 1: Write the failing tests.**
  - `TestRouteCtxAsk` with `testDeps(t)`; its settings have deny `Bash(sudo *)` and ask `Bash(git push:*)`. Inputs are built as `hookio.Object` the way `bash()` does. Rows:
    - "shell ask": ctx_execute `{"language":"shell","code":"git push origin"}` gives `ask` with Reason `cmgo: this call matches your ask rule Bash(git push:*)`.
    - "python ask": ctx_execute `{"language":"python","code":"import os\nos.system('git push')"}` gives `ask`.
    - "no hit": `{"language":"shell","code":"ls"}` gives `""`.
    - "deny and ask": `{"language":"shell","code":"sudo ls && git push"}` gives `""`.
    - "batch ask": ctx_batch `{"commands":["ls","git push x"],"queries":["a"]}` gives `ask`.
    - "batch deny later": `{"commands":["git push","sudo ls"]}` gives `""`.
    - "bad input", each giving `""`:
      - `{"language":"shell","code":5}`;
      - `{"commands":"git push"}`;
      - `{"commands":["git push",5]}`;
      - `{"commands":[]}`;
      - `{}`.
    - "subagent": the "shell ask" input with `subagent=true` gives `ask`.
    - "no policy": `d.Policy = nil` gives `""`.
  - `TestFormatAskReason`: `Format(Decision{Action:"ask", Reason:"r"})` gives `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"r"}}` + `"\n"`. The existing ask row at `format_test.go:25` uses `Reason:"ignored"`; change it to `Reason:""` (same expected output, no reason).
  - `route_test.go` `check()` (:58-79) has no `case "ask"`; add `case "ask": got = dec.Reason`, so ask rows compare the reason (the Bash "ask" row then checks it is `""`).
  - `hookcmd`: `TestPreToolUseCtxExecuteAsk`, following the existing pretooluse end-to-end tests. Write the scratch project settings with an ask rule and pipe a `mcp__cmgo__ctx_execute` payload. Stdout is the ask JSON with the reason, exit 0, and no `cmgo.db` is created (no store opened).
- [ ] **Step 2: Run** `go test ./internal/routing ./internal/hookcmd -run 'CtxAsk|FormatAskReason|CtxExecuteAsk' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Two `case` labels in `Route` (`ToolPrefix + "ctx_execute"`, `ToolPrefix + "ctx_batch"`).
  - Read `commands` as `raw, _ := toolInput.Get("commands"); var cmds []string; if json.Unmarshal(raw, &cmds) != nil || len(cmds) == 0 { passthrough }` (`Get` returns two values; the length check also covers `null`).
  - In `Format`, `case "ask"` sets the reason only when `dec.Reason != ""`.
  - `Events` records nothing for ask; check that it stays so.
- [ ] **Step 4: Run** `go test ./internal/routing ./internal/hookcmd -count=1`. Expected: PASS, `TestGoldenPreToolUse` included (no golden change).
- [ ] **Step 5: Commit** `feat(routing): ask before ctx_execute and ctx_batch calls that match a permissions.ask rule (upstream #1465)`.

### Task 3: Matcher, doctor, bench (spec §4, §5)

**Files:**
- Modify: `internal/install/hooks.go` (row 0), `internal/install/status.go` (`Status.StaleMatchers`, `ownBinary` returns the matcher), `internal/doctor/settings.go` (`checkHooks`), `bench/hook-latency.py` (one case)
- Test: `internal/install/hooks_test.go` (`TestHookEvents`, `TestPreToolUseMatcher`), `internal/install/status_test.go`, `internal/doctor/settings_test.go`; grep `cmd/cmgo` tests for `Bash|WebFetch|Agent` and update every pin

**Interfaces:**
- Produces:
  - `Status.StaleMatchers []string`, in `HookEvents` order, once each;
  - `func ownBinary(hooks *object, event, arg string, callAgent bool) (bin, matcher string, ok bool)`.

- [ ] **Step 1: Write the failing tests.**
  - `TestPreToolUseMatcher` wants the new matcher.
  - `TestInspectStaleMatcher`: a settings file whose PreToolUse cmgo entry has matcher `Bash|WebFetch|Agent` gives `StaleMatchers == ["PreToolUse"]` and `Events` still holding PreToolUse. A file written by `Install` gives `StaleMatchers` empty.
  - `TestCheckHooksStaleMatcher`: `checkHooks` with that Status gives `[WARN] Hooks: PreToolUse matcher out of date — fix: cmgo install`. A fresh install gives the `[OK]` line. The missing-event WARN still wins when both apply.
  - `TestInstallUpdatesMatcher`: `Install` over a file with the old matcher leaves exactly one PreToolUse cmgo entry, with the new matcher.
  - Update `TestInspectPartial` (`status_test.go:42`, PreToolUse matcher `""`: want `StaleMatchers: []string{"PreToolUse"}`) and `TestInspectTellsMatchersApart` (`:87`, PostToolUseFailure `"Bash|Read"`: want `[]string{"PostToolUseFailure"}`); both compare the whole `Status`.
- [ ] **Step 2: Run** `go test ./internal/install ./internal/doctor -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Change the row 0 matcher.
  - `Inspect` appends the event to `StaleMatchers` when `matcher != he.Matcher`, for non-CallAgent rows.
  - `checkHooks` checks it after the missing check.
  - In `bench/hook-latency.py`, write `<project>/.claude/settings.json` with ask `["Bash(git push:*)"]` (check the existing bench cases still pass with it), and add two cases with the 10 ms limit of the other pretooluse cases:
    - `pretooluse ctx_execute shell`: `tool_name` `mcp__cmgo__ctx_execute`, `tool_input` `{"language":"shell","code":"ls -la"}`, output must be empty;
    - `pretooluse ctx_execute ask`: code `git push x`, output must contain `"permissionDecision":"ask"`.
- [ ] **Step 4: Run** `go test ./... -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(install): PreToolUse matches ctx_execute and ctx_batch; doctor warns on an old matcher`.

**Checkpoint** (all tasks): send the reviewer the following:
- gofmt output, `go vet ./...`, `go test ./... -count=1`, and the `-race` tail for `./internal/security ./internal/routing ./internal/hookcmd ./internal/install ./internal/doctor`;
- `go list -deps ./cmd/cmgo-hook | grep -E 'mcpserver|executor|/fetch|/walk'` (empty);
- the commit list;
- 3 runs of `python3 -I bench/hook-latency.py bin/cmgo-hook 100` with the load average (a crash check only, not a verdict).
