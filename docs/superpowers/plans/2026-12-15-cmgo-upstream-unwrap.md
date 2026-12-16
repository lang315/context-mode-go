# Plan: PR 8, unwrap command wrappers before Bash(...) rule matching

Spec: `docs/superpowers/specs/2026-12-15-cmgo-upstream-unwrap-design.md` (read it whole first; §2 is the algorithm, §3 the test rows). Facts: `docs/superpowers/research/2026-12-15-upstream-v2.2.20/facts-8.md`. Branch `upstream-unwrap`, base PR 7b (`upstream-v2220-ask`).

Rules: CLAUDE.md. TDD: write the test rows first, see them fail, then code. Commits in English, Conventional Commits, no session links. Do not push. Do not touch goldens or existing test rows: if one turns red, stop and report.

## Task 1: `unwrapForms` (internal/security/unwrap.go)

- Word splitter with byte offsets and dequoted values (spec §2 "Words"). Keep it local to `unwrap.go`; do not import `capture` or `routing`.
- `unwrapForms(el string, depth int) []string` per spec §2: assignments, wrapper table, option walk, `timeout` duration, `command -v/-V` refusal, shells `bash`/`sh`/`zsh` with a `c` flag, recursion cap 32 for scripts, ASCII-lowercased wrapper names, raw remainder text (trimmed) as each form.
- `elementsFor(els []string) []string`: each element, then its `unwrapForms(el, 0)`.
- Tests `unwrap_test.go`:
  - `TestUnwrapForms`: exact form lists for every single-element §3 input (use `xargs -n 1 git push x` → `["git push x"]`; the piped `echo a | xargs …` row is two elements and belongs in `TestAskUnwrap`; e.g. `sudo env FOO=1 git push x` → `["env FOO=1 git push x", "git push x"]`; `bash -c 'git push x'` → `["git push x"]`; `bash -o pipefail -c "a | git push x"` → `["a", "git push x"]`; `timeout git push x` → `nil`; `command -v git` → `nil`; `sudo` → `nil`; `bash script.sh` → `nil`; `SUDO git push x` → `["git push x"]`; `/usr/bin/sudo git push x` → `nil`).
  - `TestUnwrapTerminates`: 200 × `sudo ` + `git push x` returns 32 forms and no panic (peel cap); a 12-level nested `bash -c` built with `strconv.Quote` per level returns without panic (do not go deeper: each level doubles the string). Test the depth cap through the argument: `unwrapForms("bash -c 'git push x'", 31)` → `["git push x"]`, at depth 32 → nil.
  - `env - git push x` → `["- git push x"]`; `env -S 'git push x'` → nil (spec §2 step 3/4).
  - Unterminated quote (`bash -c 'git push x`) gives `["git push x"]`.

Commit: `feat(security): unwrap command wrappers for rule matching`.

## Task 2: wire it in

- `command.go`: `matchCommand` uses `elementsFor(collectCommandElements(cmd))`; `matchCommandLines`' fallback uses `elementsFor(lineSegments(cmd))`.
- `ask.go`: `askMatch` uses `elementsFor(...)` on both passes.
- `evaluate.go`: compute `ext := elementsFor(els)` once, before the file loop. Files stay outer as now; per file, the ask check runs over `ext` (return ask on the first hit), then the allow check over the plain `els` (spec §1, Q216). Same decisions as today for every input with no wrapper (allow never returned early).
- Tests (new rows only):
  - `ask_test.go` `TestAskUnwrap`: every ask row of spec §3 through `AskCommand`, plus `AskCode("python", "subprocess.run('sudo git push x')")` asks.
  - New tests use their own settings (do not reuse `TestEvaluateCommandOneFile`'s, which deny `Bash(sudo *)`); a row meant to prove unwrap must have no rule that matches the element itself.
  - `command_test.go` `TestCheckCommandUnwrap`: `sudo rm -rf /tmp/x` blocked by `Bash(rm -rf *)` alone; with `Bash(sudo *)` listed first or second, the pattern is `Bash(sudo *)`; `bash -c 'rm -rf /tmp/x'` blocked; `# don't\nsudo rm -rf /tmp/x` blocked with only `Bash(rm -rf *)` (line fallback + unwrap).
  - `evaluate_test.go` `TestEvaluateCommandUnwrap`: `sudo rm -rf /tmp/x` → deny `Bash(rm -rf *)`; `sudo git push x` with ask `Bash(git push *)` → ask with that pattern; `Bash(env *)` ask matches `sudo env FOO=1 git push x`; allow `Bash(git status)` + `sudo git status` → `("ask", "")` (allow not unwrapped).
  - `internal/routing/route_test.go` (uses `testDeps`: deny `Bash(sudo *)`, ask `Bash(git push:*)`): ctx_execute shell `timeout 5 git push x` asks with reason `cmgo: this call matches your ask rule Bash(git push:*)`; Bash `FOO=1 sudo ls` is denied with `Bash(sudo *)`. Both match only through unwrap.

Commit: `feat(security): deny and ask rules see through wrappers (upstream unwrap)`.

## Task 3: bookkeeping and gates

- `testdata/golden/HOOKS-KNOWN-DIFFS.md`: add the `routing:wrapper-unwrap` row (spec §4 wording; same table shape as `routing:bash-read-guidance`).
- `internal/routing/replay_test.go`: `TestWrapperUnwrapRowExists` (spec §4).
- Gates: `gofmt -l .` empty; `go vet ./...`; `go test ./... -count=1` (23 ok); `go test -race -count=1 ./internal/security ./internal/routing ./internal/mcpserver`; `go list -deps ./cmd/cmgo-hook | grep -E 'mcpserver|executor|/fetch|/walk'` empty; `python3 -I bench/hook-latency.py bin/cmgo-hook 100` with `uptime` before (pretooluse rows).

Commit: `test(routing): list wrapper unwrap as a known hook difference`.

## Checkpoint

Write the report (commits, deviations, gate tails, bench pretooluse rows with load) to the checkpoint file named in your brief, end with "checkpoint written", and wait. The reviewer edits CLAUDE.md and the 7b spec note.
