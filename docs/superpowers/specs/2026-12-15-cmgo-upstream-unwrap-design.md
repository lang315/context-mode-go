# PR 8: unwrap command wrappers before Bash(...) rule matching

Status: approved (Q212-Q221, 2026-12-15; review corrections and Q226, Q227 the same day). Facts: `docs/superpowers/research/2026-12-15-upstream-v2.2.20/facts-8.md`. Base: PR 7b (`upstream-v2220-ask`).

## Problem

cmgo matches `Bash(...)` deny and ask rules against the elements of a command (`collectCommandElements`: chained segments and `$( )`/backtick bodies, plus the line fallback for ctx_* calls). A wrapper hides the command from a rule: `sudo git push x`, `env FOO=1 git push x`, `timeout 5 git push x` and `bash -c 'git push x'` do not match `Bash(git push *)`. Upstream v2 (`src/core/policy/unwrap.ts`, since v2.0.0) peels wrappers first. Claude Code peels a fixed list for its own Bash rules (`timeout`, `time`, `nice`, `nohup`, `stdbuf`, `command`, `builtin`, `noglob`, and any leading assignment for deny and ask), but not `sudo`, `env` or `bash -c`; it applies no Bash rule to `ctx_execute`/`ctx_batch` at all, so for those cmgo is the only check.

The TS fork (a5e6dd31) has no unwrap: this goes beyond the fork, like `routing:bash-read-guidance`.

## §1 Where (Q212, Q216, Q217)

One seam in `internal/security`: `elementsFor(els []string) []string` returns each element followed by its unwrapped forms (§2). It feeds:

- deny: `matchCommand` (used by `CheckCommand` and by `EvaluateCommand`'s deny step) and `matchCommandLines`' line-fallback pieces;
- ask: `askMatch` (hook ask for ctx_execute/ctx_batch, both the element pass and the line-fallback pass) and `EvaluateCommand`'s ask loop (Bash route);
- not allow: `EvaluateCommand`'s allow check keeps the plain element list (Q216), so `allAllowed` and the reported allow pattern are unchanged.

`collectCommandElements` itself does not change (its exact lists are pinned by `TestCollectCommandElementsBaseOrder` and the count test). The Bash route keeps no line fallback (TS parity). Non-rule checks (curl/wget redirect, build tools, Bash read guidance) do not use unwrap (Q219).

The element itself always comes first, so every rule that matches today still matches: no decision gets weaker. A decision can get stricter: with allow `Bash(sudo *)` and deny `Bash(rm -rf *)`, `sudo rm -rf /x` is now denied (pinned in `TestUnwrapCanStrengthen`). A deny `Bash(sudo *)` still blocks `sudo ls` (goldens `pretooluse:13`, `:14` unchanged). Within one element an unwrapped form can only add a hit after the element's own. Across elements the named pattern can also change: the forms of an earlier element come before a later element, so `sudo rm -rf /x; curl y` with deny `Bash(rm -rf *)` and `Bash(curl *)` now names `Bash(rm -rf *)` (before, `Bash(curl *)`), pinned in `TestUnwrapNamesEarlierElementFirst`.

## §2 Unwrapping one element (Q213, Q214, Q215, Q218, Q220)

`unwrapForms(el string, depth int) []string`, new file `internal/security/unwrap.go`.

Words: split `el` into shell words with their byte offsets: whitespace separates words outside quotes; `'…'` is literal; `"…"` honours `\"` and `\\`; outside quotes a backslash escapes the next byte; an unterminated quote runs to the end; a backslash-newline (`\` then `\n` or `\r\n`) outside quotes is whitespace. Each word has its raw span and its dequoted value.

Peel loop, starting at word 0, with `forms` empty:

0. Leading `(` (Q226): strip every leading `(` of the current word; a word that is only `(` is skipped. If anything was stripped, append the remainder (raw text to the end of `el`, trimmed) as a form. This runs at the top of every step, so `! (sudo rm -rf /x)` peels through the paren.

1. Leading assignments: while the word's dequoted value matches `^[A-Za-z_][A-Za-z0-9_]*\+?=`, skip it. If any were skipped and a word remains, append the raw text from that word to the end of `el` (trimmed) as a form.
2. Wrapper: lowercase the dequoted word (ASCII). If it is `bash`, `sh` or `zsh`, apply Shells (below) and end. Otherwise compare it with the table below. Not a wrapper: stop.
3. Skip the wrapper's options: `--` ends options (skip it); a bare `-` is not an option, it is the next word (so `env - git push x` peels to `- git push x` and stops there: not unwrapped, as upstream); a `--long` word is skipped, and its next word too when it is in the wrapper's value-taking long list (a `--long=value` word is one word); a `-xyz` cluster is skipped, and when its first char that is a value-taking short is the cluster's last char, the next word is skipped too; a cluster with a refused char (`command -v`, `-V`) is not a wrapper shape: stop. `sudo` and `env` also skip `NAME=val` words here. `timeout` then needs a duration word (`^\.?[0-9]`: macOS `/usr/bin/timeout` accepts `.5`, `1e3`, `0x5`), else stop.
4. No word left: stop (the wrapper stays as written; e.g. `env -S 'git push x'`, whose `-S` takes the string as its value: known limit, as upstream). Else append the raw text from the next word to the end of `el` as a form and go to step 1 with that word. At most 32 peels per element (Q218 cap); then stop.

| wrapper | value shorts | value longs | other |
|---|---|---|---|
| `sudo` | `ugpChDrtUTR` | `--user --group --prompt --chdir --host` | skips `NAME=val` |
| `env` | `uCSP` | `--unset --chdir --split-string` | skips `NAME=val` |
| `time` | `fo` | `--format --output` | |
| `nice` | `n` | `--adjustment` | |
| `timeout` | `sk` | `--signal --kill-after` | duration word required |
| `command` | | | refuses `-v`, `-V` |
| `xargs` | `aEdILnPsJR` | `--arg-file --delimiter --max-args --max-procs --max-chars` | |
| `nohup`, `builtin`, `noglob` | | | |
| `!`, `{`, `if`, `then`, `elif`, `else`, `do`, `while`, `until` (Q226) | | | no options are walked |
| `stdbuf` | `ioe` | `--input --output --error` | |

(Upstream's table for the first seven, plus the macOS value options `env -P`, `xargs -J`/`-R`; `nohup`, `stdbuf`, `builtin`, `noglob` from Claude Code's list. Not handled: `rtk`, `doas`, `eval`, `su -c`, `exec`, `setsid`, `ionice`, `dash`/`ksh`/`fish -c`.)

Shells: when the current word (lowercased) is `bash`, `sh` or `zsh`: walk its options; a `-`/`+` word containing `c` marks a script; `-o +o -O +O` and `--rcfile`, `--init-file` skip their next word; a `--long` word is skipped. The first non-option word is the script when a `c` flag was seen, else stop (`bash script.sh` is not unwrapped). The script is the word's dequoted value. Its forms are, in order, each element `e` of `collectCommandElements(script)` followed by `unwrapForms(e, depth+1)`, while `depth < 32`; at the cap the script is not opened. The shell form ends the loop (words after the script are `$0` and arguments).

Forms keep the raw text as written: quotes stay, `/usr/bin/git push` is not shortened to `git push` (Q215 known limit), and a wrapper written as a path (`/usr/bin/sudo`) is not recognized.

Order of `forms`: each peel's remainder in peel order, then a shell's script elements. For `sudo env FOO=1 git push x` the forms are `env FOO=1 git push x` (after `sudo`), then `git push x` (after `env`, whose option walk skips `FOO=1`).

Cost: one pass over `el` per peel; scripts recurse at most 32 deep on strictly shorter strings.

## §3 Examples (test rows)

Ask rule `Bash(git push *)`, deny rule `Bash(rm -rf *)`:

| input | result |
|---|---|
| `sudo git push x` | ask `Bash(git push *)` |
| `sudo -u bob -E git push x` | ask |
| `env -i -u HOME A=1 B=2 git push x` | ask |
| `FOO=1 git push x` | ask |
| `timeout -s KILL 2.5m git push x`, `timeout 5 git push x` | ask |
| `timeout git push x` | none (no duration) |
| `nice -n 10 git push x`, `nohup git push x`, `stdbuf -oL git push x`, `command git push x`, `builtin git push x`, `noglob git push x`, `time -p git push x` | ask |
| `command -v git` | none |
| `echo a \| xargs -n 1 git push x` | ask |
| `bash -c 'git push x'`, `sh -c "git push x"`, `zsh -lc 'git push x'`, `bash -o pipefail -c "a \| git push x"` | ask |
| `bash -c 'sudo env X=1 git push x'` | ask |
| `bash script.sh` | none |
| `sudo rm -rf /tmp/x` | deny `Bash(rm -rf *)` via the form; with `Bash(sudo *)` also present, deny reports `Bash(sudo *)` (element first) |
| `SUDO git push x` | ask (wrapper name lowercased) |
| `(sudo rm -rf /x)`, `{ sudo rm -rf /x; }`, `! sudo rm -rf /x`, `! (sudo rm -rf /x)`, `if sudo rm -rf /x; then :; fi`, `sudo \⏎rm -rf /x`, `timeout .5 rm -rf /x` | deny `Bash(rm -rf *)`, on the Bash route too (Q226) |
| `env -P /usr/bin git push x`, `xargs -J % git push %`, `bash --rcfile /dev/null -c 'git push x'` | ask |
| `/usr/bin/sudo git push x`, `sudo /usr/bin/git push x` | none (Q215 limit) |
| `sudo` alone, `env` alone | none, no panic |
| 200 × `sudo ` + `git push x` | terminates, no panic; forms stop after 32 peels, so `git push x` is not reached (cap) |
| `bash -c 'git push x'` at depth 31 / at depth 32 | `["git push x"]` / nil (cap) |

`Bash(env *)` matches `sudo env FOO=1 git push x` (intermediate form, Q214; upstream does not). Allow: `EvaluateCommand("sudo git status")` with allow `Bash(git status)` still returns the default ask (allow not unwrapped).

## §4 Parity bookkeeping (Q221)

- `testdata/golden/HOOKS-KNOWN-DIFFS.md` gains a `routing:wrapper-unwrap` row: deny and ask rules match a command behind the wrappers of §2 on the Bash route and on ctx_execute/ctx_batch; TS fork matches the written text only; follows upstream v2 `unwrap.ts` with the §2 additions.
- `internal/routing/replay_test.go` gains `TestWrapperUnwrapRowExists` in the style of `TestKnownDiffsRowExists`: the row exists, and `Route("Bash", bash("timeout 5 sudo ls"), false, testDeps(t))` is a deny with `Bash(sudo *)` (`testDeps` denies `Bash(sudo *)`; the TS fork lets the command through).
- No golden changes. If one turns red, stop.
- 7b spec: the "Known limit … does not unwrap" sentence in §2 and the "Not in scope" item get "(lifted by PR 8, spec `2026-12-15-cmgo-upstream-unwrap-design.md`)".
- CLAUDE.md (reviewer): the `internal/security` sentence names unwrap; "matches the TS fork … byte for byte" gains "except the listed `routing:` extensions".

## §5 Latency

Unwrap runs only where rules are read (Bash route with a policy, ctx_* calls). Tokenizing a typical command is microseconds. The bench's `pretooluse bash compound (8 stats)` and ctx_execute cases must stay within their limits; no new bench case.

## Not in scope

`/usr/bin/` path wrappers and basename matching; abbreviated long options (`timeout --sig KILL`, Q227); `eval`, `su -c`, `doas`, `rtk`; unwrap for non-rule checks; `Read(...)` rules; the quadratic nested `$(` cost (7b Q209).
