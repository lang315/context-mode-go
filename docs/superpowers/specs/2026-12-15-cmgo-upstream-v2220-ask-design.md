# cmgo PR 7b: `permissions.ask` for ctx_execute and ctx_batch (upstream v2.2.20 T5)

Status: accepted 2026-12-15 (owner decisions Q193-Q202). Facts: `docs/superpowers/research/2026-12-15-upstream-v2.2.20/facts-7b.md` (cited `A`/`B` + number). Upstream: #1465, commit 35a67328 (U: = `upstream/context-mode` at v2.2.20).

## Problem

A user's Claude Code `permissions.ask` rule such as `Bash(git push *)` makes Claude Code prompt before a Bash call that matches it. The same command run through `mcp__cmgo__ctx_execute` (`language: "shell"`) or `mcp__cmgo__ctx_batch` runs without a prompt, because:

- cmgo's PreToolUse hook is registered with matcher `Bash|WebFetch|Agent` (C:internal/install/hooks.go:20), so it never sees a ctx_* call (B4);
- the server-side check is deny-only (C:internal/mcpserver/execute.go:105, batch.go:66) and MCP has no per-call ask channel (B2).

On this machine, `mygo` has 24 ask rules (`git push`, `gh pr merge`, ...). Upstream fixed this in v2.2.9 (A3).

## §1 Hook decision (Q193, Q195, Q200)

`routing.Route` gains two cases, `mcp__cmgo__ctx_execute` and `mcp__cmgo__ctx_batch` (`ToolPrefix + "ctx_execute"`, `ToolPrefix + "ctx_batch"`). For each:

1. No policy (`d.Policy == nil`) or no text to check (missing/non-string `code`; `commands` missing, not an array of strings, or empty): passthrough.
2. A deny rule matches (the same check the server makes: `CheckCodeMatch(language, code)` for ctx_execute; `CheckCommand(c)` for each of `commands`): passthrough. The server then blocks with its existing reply; the user is never asked about a call that will be blocked anyway, and the deny reply and goldens stay as they are.
3. An ask rule matches (§2): `Decision{Action: "ask", Reason: "cmgo: this call matches your ask rule " + pattern}` (Q197).
4. Else passthrough.

Allow rules are not read for ctx_* (Q195): a new ask-only lookup, not `EvaluateCommand` (which lets an earlier file's allow beat a later file's ask and returns a default `ask` with no pattern, B1). This is upstream parity (A3) and Claude Code's own order (deny, then ask, then allow).

Known limit: a ctx_execute whose `file` the server will refuse (Read-denied or outside the roots) and whose code hits an ask rule gets a prompt and is then blocked; the hook cannot check roots.

A subagent's call is treated the same as the main session's (Q200; upstream parity, A3). An `ask` records no event (as the Bash ask today, B3).

## §2 Matching (Q194, Q196)

- `language: "shell"`: the code goes through the Bash matcher (`collectCommandElements`: split on `&&`, `||`, `;`, `|`, `&`, newlines outside quotes, plus `$()`/backtick subshells) against each settings file's `bashAsk`, in the same loop order as `matchCommand` (elements outer, files inner). Glob semantics are cmgo's `globToRegex` (case-insensitive on darwin; `Bash(x *)` also matches bare `x`), the same as deny and the Bash route.
- Other languages: each command `extractShellCommands(code, language)` finds (the embedded-command extractor deny uses) goes through the same lookup. Text that only mentions a command (`print('git push')`) is not asked about; upstream asks there (#1470 word-start match). This keeps ask consistent with deny (decision Q29 of the security spec dropped whole-code matching).
- `ctx_batch`: each string of `commands` goes through the Bash-matcher lookup; the first command with a hit decides.
- `ctx_execute` `file`: no ask check (Q196). `Read(...)` ask entries stay unparsed.
- Known limit (correction to the Q194 wording, recorded 2026-12-15): cmgo's matcher does not unwrap `sudo`, `env`, `bash -c '...'` and the like, so `sudo git push` does not match `Bash(git push *)`. Deny and the Bash route have the same limit today; upstream unwraps (A2). Out of scope here. Lifted by PR 8 (spec `2026-12-15-cmgo-upstream-unwrap-design.md`).

- Line fallback (Q204, Q205, Q207, recorded 2026-12-15): `collectCommandElements` treats a bare `'` as an open quote to the end of the code, so `# don't` on one line hid a command on the next, and `if…then`, `for…do`, `( )`, `{ }`, `!` and runs of spaces or tabs hid one too. When no element matches, `lineSegments` (`internal/security/lines.go`) splits the code on newlines and `; & | ( ) { }` and backticks, tracking `'`/`"` within one line only (the quote state resets at every newline), joins a backslash-newline, drops a `#` comment that starts a word, drops leading `if`/`while`/`until`/`then`/`do`/`else`/`elif`/`!`, collapses whitespace, and looks the pieces up again. It backs the ask lookup and the server-side deny (`CheckCommand`, `CheckCodeMatch`), so ctx_execute and ctx_batch get it; the Bash route (`EvaluateCommand`) is unchanged (TS parity). Known limits, pinned in `lines_test.go`: a stray quote earlier on the same line still hides a command after it (`echo don't; git push`); the later lines of a quoted string that spans lines are checked as commands (`echo 'x⏎sudo ls'` is blocked); `${#x}; git push` is missed by the fallback (the `{` split makes `#` look like a comment).
- Nested `$(` (Q206, Q208): the base matcher recursed into every nested body from every level (2^depth; depth 26 passed the 60 s hook timeout). `collectCommandElements` now recurses into each body once (a seen set); the extractor is unchanged, so every decision and pattern equals the base. Cost is quadratic in nesting depth (depth 2,000 = 0.6 s; about 75,000 levels, a 150 KB command, would pass the hook timeout). Known limit, accepted (Q209), in the backlog.

Settings files: unchanged, `<project>/.claude/settings.local.json`, `<project>/.claude/settings.json`, `<claude dir>/settings.json` (Q202: no managed settings, no `~/.claude/settings.local.json`).

## §3 Output

`routing.Format` puts `permissionDecisionReason` on an `ask` only when `Reason` is non-empty:

```json
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"cmgo: this call matches your ask rule Bash(git push *)"}}
```

The Bash route's ask keeps no reason (TS fork parity; the `format_test.go:25` row changes only its input `Reason` from `"ignored"` to `""`).

## §4 Install and doctor (Q198, Q199)

- `install.HookEvents` row 0 matcher becomes `Bash|WebFetch|Agent|mcp__cmgo__ctx_execute|mcp__cmgo__ctx_batch` (one row; `Inspect`/`checkHooks` counting unchanged). The live install applies it only after the owner runs `cmgo install` (it strips cmgo entries by command shape and re-adds them).
- `install.Status` gains `StaleMatchers []string`: the events (non-`CallAgentMatcher` rows) whose cmgo entry is found under a matcher that differs from the row's matcher. This covers every non-CallAgent row, so an install with an older PostToolUse matcher warns too; with two cmgo entries for one event the first one's matcher counts (`cmgo install` leaves one). `checkHooks`, after the missing-event check and before the CallAgent check, returns `[WARN] Hooks: <events> matcher out of date — fix: cmgo install` when it is non-empty.

## §5 Latency

The new cases read the settings files (up to 3 stats + parses) only for a ctx_execute/ctx_batch call, as a Bash call does today (B6). No other tool's path changes. No store is opened for an ask or a passthrough. `bench/hook-latency.py` gains a `pretooluse ctx_execute shell` case (p95 limit 10 ms, as the other pretooluse cases).

## §6 Bypass mode (Q201)

The Claude Code docs say a hook `ask` prompts in `auto` mode and is denied in `dontAsk`, and are silent for `bypassPermissions` (`--dangerously-skip-permissions`). If bypass skips the prompt, the call runs as it does today; nothing gets worse. After the owner installs, the reviewer checks once live in a `mygo` session (ask rule `Bash(git push)`, with a harmless command that matches only that rule, e.g. `git push --dry-run` in a scratch repo) and records the result here.

**Result (2026-12-24, Claude Code v2.1.357, cmgo 5314191).**
- **Setup:** an interactive session started with `--dangerously-skip-permissions`, in a scratch repo whose remote is a local bare repo. The project ask rule was `Bash(git push *)`.
- **Call:** `ctx_execute` with `git push --dry-run origin main`.
- **Outcome:** Claude Code stopped and showed "Hook PreToolUse:mcp__cmgo__ctx_execute requires confirmation for this tool: cmgo: this call matches your ask rule Bash(git push *) [settings]", with Yes / Yes, and don't ask again for this tool in this project / No. Choosing No interrupted the call.
- **Conclusion:** bypass mode does not skip a hook `ask`. The call waits for the user, as in `auto` mode.

`Bash(git push)` (no wildcard) matches only the bare `git push`, so the check used the wildcard form. mygo has both.

## §7 Parity tests

No golden changes: TS hook goldens 25, 26, 28-30 (ctx_* tool names) stay known diffs with `""` output — case 26 (`sudo ls`, a deny) is a passthrough under §1 step 2, and no golden case has an ask rule. The `HOOKS-KNOWN-DIFFS.md` rows for those cases get one sentence each: cmgo now routes ctx_execute/ctx_batch for ask rules only; deny stays server-side.

## §8 CLAUDE.md (reviewer)

Hooks paragraph: "`pretooluse` routes or blocks tools" gains "and asks before a `ctx_execute` (shell code, or commands embedded in other code) or `ctx_batch` command that matches a `Bash(...)` `permissions.ask` rule (`cmgo: this call matches your ask rule <rule>`; deny stays in `serve`; allow rules are not read)". Doctor sentence: a PreToolUse matcher older than the binary's is a WARN.

## Not in scope

- Unwrapping `sudo`/`env`/`bash -c` (§2 known limit; lifted by PR 8).
- Word-start text match on non-shell code (upstream #1470).
- `Read(...)` ask rules; managed settings.
- T6/I1 (code-text deny), D10 (doctor rule count), H1, H2 (delta.md).
