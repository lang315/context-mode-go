# Facts for PR 8: wrapper unwrap before Bash(...) rule matching

Sources read (no code run, no branch switch): upstream clone `upstream/context-mode` (HEAD 5d3c185a, `v2.2.20-38`), old TS fork `/Users/lang/GolandProjects/github.com/lang315/context-mode` (a5e6dd31, v1 `1.0.169-lang315.4`), cmgo main checkout on branch `upstream-v2220-ask` (3d489b1).
All upstream paths are relative to `upstream/context-mode/`. Everything below about upstream behaviour is read from source, not executed (no node allowed).

## 1. Upstream unwrap logic

There is no `src/security.ts` upstream (that is v1). v2 puts it in `src/core/policy/`: `unwrap.ts` (150 lines), `decide.ts`, `user-deny.ts`, `parse.ts`, `lexer.ts`.

### 1.1 Wrapper table (`src/core/policy/unwrap.ts:18-28`)

| wrapper | value-taking short opts | value-taking long opts | NAME=val skipped | other |
|---|---|---|---|---|
| `sudo` | `ugpChDrtUTR` | `--user --group --prompt --chdir --host` | yes | |
| `env` | `uCS` | `--unset --chdir --split-string` | yes | |
| `time` | `fo` | `--format --output` | no | |
| `nice` | `n` | `--adjustment` | no | |
| `timeout` | `sk` | `--signal --kill-after` | no | `duration: true`: after options a duration word must follow (`isDuration`: starts with digit, digits/`.`, optional last char in `smhd`), else not a wrapper |
| `command` | none | none | no | `refuseShorts: "vV"`: `command -v x` / `-V` stays as-is |
| `xargs` | `aEdILnPs` | `--arg-file --delimiter --max-args --max-procs --max-chars` | no | |
| `rtk` (since v2.2.1, #1388) | none | none | no | `subcommands: ["proxy","bypass"]`: first arg must be one of these, else as-is |

Shells (`unwrap.ts:29-34`): `SHELLS = ["bash","sh","zsh"]` (zsh added in 9fba2c52), `SCRIPT_FLAG = "c"`, `SHELL_VALUE_OPTS = ["-o","+o","-O","+O"]`.

NOT handled upstream (verified: absent from `WRAPPERS`/`SHELLS`, and `grep -n eval|nohup` finds nothing in unwrap.ts): `nohup`, `eval`, `exec`, `doas`, `setsid`, `stdbuf`, `ionice`, `watch`, `su -c`, `ssh host cmd`, `dash`/`ksh`/`fish` as `-c` shells, `builtin`, `chroot`, `flock`. `eval` is not unwrapped at all. So "nohup" and "eval" from our wish list have no upstream precedent.

### 1.2 Peel algorithm (`unwrap.ts:52-84`, `peel(w, args)`)

```
if w.subcommands: args[0] must be in it, else return null; k = 1
while k < args.length:
  a == "--"                      -> k++, break
  w.assignments && isAssignment  -> k++, continue          # NAME=val / NAME+=val
  a starts with "--"             -> k++; if a in valueLongs: k++ ; continue   # "--user=x" is one word, so fine
  a starts with "-" (len>1)      -> k++; refuseShorts char in a => return null;
                                   scan cluster chars: first char in valueShorts: if it is the LAST char of the cluster, k++ (skip value); break
                                   continue
  else break
if w.duration: need args[k] isDuration, else null; k++
return k < args.length ? args.slice(k) : null            # no command left => null (stay as-is)
```

Consequences read from the code:
- `sudo -u bob -E curl` skips `-u bob` and `-E`. `sudo -ubob` (value glued) works because `u` is not last in the cluster.
- `env -i -u HOME A=1 B=2 curl`: `-i` skipped, `-u HOME` skipped, assignments skipped.
- `env -S 'git push'`: `-S` is a value short, so the split string is skipped as an option value and nothing is left, so it returns null and stays `env` (the `-S` payload is never parsed).
- `timeout -s KILL 2.5m curl`, `timeout --preserve-status 10 curl` work; `timeout curl x` (no duration) stays as-is.
- `nice -5 curl` works (`-5` is just an unknown short, skipped); `nice -n 10 curl` works.
- `xargs -n 1 -I {} curl`: works. `xargs -I{} curl`: works. Bare `xargs` or `xargs -0` stays.
- Unknown options are skipped only if they start with `-`; an option that takes a value but is not in the table (e.g. `sudo -X val cmd`) makes `val` the command. No error.
- Loop is `for(;;)` in `expand`; each pass consumes at least the wrapper word, so `sudo `x200 + `curl x` terminates (tested).

### 1.3 Words come from the parser, already dequoted and base-named

`parse.ts:311-317` (`simple`): leading `NAME=val` words are dropped (not in args), `argv0 = baseName(dequote(first word))` (so `/usr/bin/sudo` becomes `sudo`, `./gradlew` becomes `gradlew`), `args = rest.map(dequote)`, `raw = ` source slice of that one simple command. `baseName` (`parse.ts:61`) keeps the text after the last `/`. `dequote` (`lexer.ts:335`) strips `'..'`, `"..."`, `$'..'`, backslash escapes. Wrapper name test is `argv0.toLowerCase()` (`unwrap.ts:114`), so `SUDO rm -rf /` unwraps; wrapper arguments are compared case-sensitively.

Pipeline/chain splitting is the parser's (`parseShell`, recursive descent, `ok:false` on unterminated quote/heredoc, coproc, select, nesting > 32); `unwrap` runs only when `parsed.ok`.

### 1.4 `bash -c` / `sh -c` / `zsh -lc` (`unwrap.ts:86-100`, `115-126`)

`shellScript(args)`: walk args; a word starting `--` is skipped (its value, if any, is then taken as the first non-option word, so `--rcfile f` makes `f` the "script" and no `-c` flag was seen, returning null); a word starting `-` or `+` that contains the letter `c` sets `script = true` (so `-c`, `-lc`, `-ic`, `-ec` all count); `-o +o -O +O` also skip their next word; first non-option word returns `script ? word : null`. So `bash script.sh` is not unwrapped, `bash -o pipefail -c "a | b"` is. Extra words after the script (`$0 args`) are ignored.

If a script is found and `depth < MAX_NEST_DEPTH` (32, `contracts/constants.ts:307`), the script string is parsed with `parseShell(script)`. If that parse is not `ok` (e.g. `bash -c "echo 'oops"`), the shell command is left as-is (`argv0 bash`). If ok, EVERY inner command is spliced and recursively expanded with `wrappedBy` `[..outer, "bash -c"]`, `redirectsToFile`/`endsInBoundedSink` ORed in from the outer; then `return` (line 125).

IMPORTANT consequence: the outer `bash -c '...'` command itself is NOT pushed to the output list. Only the inner commands are. Whether a rule such as `Bash(bash -c *)` still matches depends only on the whole-text pass (see 1.7). This is a read-of-source conclusion: `ls && bash -c 'x'` with `Bash(bash:*)`: whole text does not start with `bash`; segments seen are `ls` and `x`; so no match. Same for intermediate wrappers: for `sudo env FOO=1 git push` the matched strings are the original raw `sudo env FOO=1 git push` and the innermost `git push`; `env FOO=1 git push` is never matched, so `Bash(env *)` would not hit it. Both are upstream gaps; the design should decide whether to copy them.

`eval "..."`: not handled.

### 1.5 `$( )`, backticks, `<( )` (`unwrap.ts:136-142`)

After pushing the command, substitutions in `c.raw` (outside single quotes, `$((` skipped but its inner substitutions kept) are parsed and expanded as commands with labels `$()` `` ` `` `<()` `>()`. Not applied for the shell-splice branch (it returns earlier), which is why `bash -c "echo $(curl x)"` is not counted twice. Depth limit same.

### 1.6 Limits and quoting rules

- `MAX_NEST_DEPTH = 32` (constants.ts:307). Shell recursion: `depth < 32` else the shell command is left as-is. Substitution recursion: `if (depth >= 32) return`. Parser: more than 32 nested compounds is a ParseError `nesting-too-deep`, and a parse error means NO unwrap, only the Q4 "could match from any command start" scan (decide.ts:213-225, `couldMatchRule`).
- Quoting: the inner script is the dequoted word, so `bash -c 'sh -c "x"'` works; unknown shape is left as-is ("the safe side"). Never throws.
- Test: `sudo `x200 + `curl x`, and `bash -c <JSON.stringify(...)>` nested 20 deep, must not throw (`tests/0008-enforcement.test.mjs:512-518`).

### 1.7 How the unwrapped commands are matched against rules (`src/core/policy/decide.ts`)

`segmentHit(c, rules)` (decide.ts:202-206):

```ts
return matchesAnyDenyPattern([c.argv0, ...c.args].join(" "), rules) ?? matchesAnyDenyPattern(c.raw, rules);
```

So BOTH forms are tried per command: (a) the unwrapped argv joined with single spaces (base-named, dequoted, assignments dropped), then (b) `c.raw`. For a wrapper-peeled command `raw` is still the ORIGINAL outer segment as written (`out.push({ ...c, argv0, args, ..., wrappedBy })`, unwrap.ts:135). Therefore:
- `Bash(sudo *)` still matches `sudo ls` (via raw). Tested: `bash("echo ok && sudo ls")` reason includes `Bash(sudo *)` (tests/0008:714-717), and 13 `[W1-core]` inputs including `SUDO rm -rf /` (see section 2).
- `Bash(git push:*)` matches `sudo git push` (via the unwrapped argv).
- For shell-spliced inner commands raw is the inner command's text. For substitution bodies, raw is the body's command text.
- Before the per-segment pass, the WHOLE command text is matched once: Bash tool in `userDenyHit` (decide.ts:131-134, `matchesAnyDenyPattern(cmd, rules)`); ctx_execute shell and ctx_batch in `shellHit` (decide.ts:175-185, whole text first).
- Matcher is case-sensitive, `*` crosses anything, `cmd:*` = head then end or whitespace (user-deny.ts:200-211). Note differs from cmgo's `globToRegex`.

### 1.8 Which rule types and routes get it

| route | deny | ask | allow |
|---|---|---|---|
| Bash tool | step 3 whole text (decide.ts:81, 131-134) then `bash()` step 5a over `unwrap(parsed.commands)` with `segmentHit` (decide.ts:250-258) | Not done by the hook: step 3b ask runs only `if canonical === CTX_EXECUTE \|\| CTX_BATCH` (decide.ts:84-87); Claude Code asks for Bash itself | Allow rules are never read upstream (`user-deny.ts` `readOne` reads only `permissions.deny` and `permissions.ask`, lines 63-64) |
| ctx_execute `shell`-family language (shell, bash, sh, zsh, dash, ksh, fish; path/`.exe`/case tolerated, decide.ts:162-169) | `shellHit` (whole text, then unwrapped segments, then `inlineCodeHit` for `python -c`, `node -e` etc.) | same `userDenyHit` -> `shellHit` with the ask list (decide.ts:84-87) | not read |
| ctx_batch commands (each string) | `shellHit` | same | not read |
| ctx_execute non-shell language | `codeTextHit` (command at any word start in the code text, no unwrap, #1433/#1470) | same | not read |
| parse error (`!parsed.ok`) | no unwrap; `couldMatchRule` scan from every command start | n/a | n/a |

Deny and ask share `userDenyHit` so unwrap treatment is identical for them. Ask on ctx_* only; deny reason prefix `USER_DENY_REASON_PREFIX`, ask `USER_ASK_REASON_PREFIX`.

Unwrap ALSO drives non-rule checks upstream: curl/wget/build size-guess denies (step 5c) and the shell-dump check (step 6a) run on the unwrapped list. cmgo's routing equivalents (`curlCheck`, `buildTool`, `bashReadGuidance`) are string based; porting that is NOT part of the rule-matching question but ADR-0008 documents it as the reason unwrap exists.

### 1.9 History and "changelog"

No CHANGELOG file exists upstream (`find . -iname 'CHANGELOG*'` empty). Release notes are the commit messages and `docs/architecture/DEVIATIONS.md`.
- `c95cd4f7` 2026-10-18 "impl(M3-E1): enforcement parser (recursive descent) + unwrap + tests, DEVIATIONS D-M3-E1-1..5" (first in `v2.0.0`, also `v2.0.0-next.1`). Added unwrap.ts with sudo, env, time, nice, timeout, command, xargs, bash -c, sh -c, `$( )`, backticks. Originally to catch curl/wget behind wrappers (ADR-0008 GP3 table, `docs/architecture/adr/0008-enforcement-rewrite-and-cap.md:122-132`, PRD.md:221, `docs/architecture/modules/08-enforcement.md` §3).
- `710ad8c7` 2026-10-18 "impl(M3-E4): decide.ts rule table..." (`v2.0.0`): first `segmentHit` + `unwrap` in the Bash route: "Each unwrapped command (as argv and as written) against the Bash rules: v1 checked every segment and subshell" (comment still at decide.ts:202). So user deny rules have matched unwrapped commands since v2.0.0, i.e. well before v2.2.7.
- `9fba2c52` 2026-10-29 (`v2.0.0`): `zsh` added to `SHELLS` (D-CDX-CAT-1, Codex runs `zsh -lc`).
- `bcd29213` 2026-11-05 (first in `v2.1.4`): D-DENY-SEGMENTS-1 and D-DENY-LINEAR-1. ctx_execute shell code and each ctx_batch command now get the same per-unwrapped-segment check as Bash (before: only the whole string was matched, so `true; rm -rf x` and `sh -c "rm -rf x"` passed `Bash(rm -rf:*)`). Also linear-time matcher. (DEVIATIONS.md:219)
- `65b0d0e1` 2026-11-16 (first in `v2.2.1`): `rtk proxy|bypass` (D-1388-RTK-UNWRAP-1, DEVIATIONS.md:316). Added the `subcommands` field.
- `35a67328` 2026-12-08 (#1465): ask rules reuse the same matcher for ctx_execute/ctx_batch (D-ASK-1).
- `eae6ff3e` 2026-12-03 (#1433) and `f313d325` 2026-12-08 (#1470): code-text matching for non-shell languages (not unwrap).
Tags: `git tag --contains` shows c95cd4f7 first in v2.0.0; the clone's tag list ends at v2.2.20-38.

## 2. Upstream tests

File `tests/0008-enforcement.test.mjs` (all other files with `sudo` only reuse `Bash(sudo *)` as a sample rule: `tests/0019-host-config.test.mjs:114-118`, `tests/fixtures/v1-cases/pretooluse.json`). No test exercises ask + wrapper, and none exercises allow.

### 2.1 Unit tests of `unwrap()` (`describe("ADR-0008 shell unwrap")`, lines 372-519)

- 383-404 "GP3 wrapper rows unwrap to curl, wrapper recorded" (`wrappedBy` in brackets): `sudo curl -s https://x.io/a.json` [sudo]; `env FOO=1 curl ...` [env]; `time curl` [time]; `nice -n 10 curl` [nice]; `timeout 5 curl` [timeout]; `echo url | xargs curl -s` [xargs]; `command curl -s ...` [command]; `bash -c "curl -s ..."` [bash -c]; `sh -c "..."` [sh -c]; `echo "$(curl -s ...)"` [$()]; `` echo `curl -s ...` `` [`]. Also `curlOf("sudo curl -s https://x.io/a.json").args` equals `["-s","https://x.io/a.json"]`.
- 406-409 plain command gets `wrappedBy []`: `ls -la` ; `FOO=1 curl -s x` yields `curl []`.
- 412-424 rtk: `rtk proxy cat "large log.txt"`, `/opt/homebrew/bin/rtk proxy /bin/cat "large log.txt"`, `rtk bypass cat ...`, `rtk bypass --skip-env -- cat ...`, `rtk proxy -- cat ...` all give argv0 `cat`, args `["large log.txt"]`, wrappedBy `["rtk"]`; `zsh -lc 'rtk proxy curl -s x'` gives `["zsh -c","rtk"]`; as-is: `rtk proxy --help`, `rtk proxy`, `rtk cat log.txt`, `rtk gain`.
- 426-436 "wrapper options are skipped": `sudo -u bob -E curl -s x` args `["-s","x"]`; `env -i -u HOME A=1 B=2 curl -s x` args `["-s","x"]`; `nice curl x`; `nice -5 curl x`; `timeout -s KILL 2.5m curl x`; `timeout --preserve-status 10 curl x`; `time -p curl x`; `ls | xargs -n 1 -I {} curl -s {}`; `command -p curl x` all find curl.
- 438-445 "unrecognized wrapper shapes stay as-is": `timeout curl x` -> `timeout`; `command -v curl` -> `command`; `ls | xargs` -> `ls`, `xargs`; `sudo` -> `sudo`; `bash script.sh` -> `bash`; `` bash -c "echo 'oops" `` -> `bash`.
- 447-450 nested: `` sudo env FOO=1 bash -c "timeout 5 curl -s x" `` wrappedBy `["sudo","env","bash -c","timeout"]`; `` bash -lc 'sh -c "curl -s x"' `` `["bash -c","sh -c"]`.
- 452-455 splice: `sh -c 'npm ci && curl -s x'` gives `[npm,[sh -c]]`, `[curl,[sh -c]]`; `bash -o pipefail -c "a | b"` gives `a`, `b`.
- 457-469 substitutions: `diff <(curl ...) <(echo x)`; `` grep x <<< "$(curl ...)" ``; `x=$(curl -s y)` gives `["",[]]`, `[curl,[$()]]`; nested `echo "$(echo "$(curl -s y)")"`; `echo '$(curl -s y)'` and `echo $((1+1))` yield only `echo`; `` bash -c "echo $(curl -s x)" `` not double counted.
- 471-479 file output / bounded sink survive: `sudo curl -o out.bin x`, `timeout 5 wget -O f x`, `` bash -c "curl -s x" > out.json ``, `` bash -c "curl -s x" | wc -c ``, `sudo curl -s x | head -c 100`, `echo u | xargs curl -s > f`.
- 481-486 `insideConstruct` survives: `deploy() { sudo curl -s ...; }; deploy`.
- 512-518 never throws / terminates: `"sudo ".repeat(200) + "curl x"`; 20-deep `bash -c` JSON-quoted nesting.

### 2.2 Decide-level tests with rules

- 688-717 `RULES = ["Bash(sudo *)", "Bash(rm -rf /*)"]`, expected deny: `echo ok && sudo rm -rf /`, `cd /tmp; sudo apt install vim`, `cat file | rm -rf /etc`, `git status\nsudo rm -rf /`, `echo a & sudo ls`, `git status $(sudo rm -rf /)`, `` git status `sudo rm -rf /` ``, `git status $(sudo rm -rf / | cat)`, `echo "$(sudo rm -rf /)"`, `echo $(printf '(x)' | cat) && sudo ls`, `git checkout $(echo $(sudo ls))`, `git status \\$(sudo rm -rf /)`, `echo $(( $(sudo rm -rf /) + 1 ))`, ``echo $(( `sudo ls` + 1 ))``, `SUDO rm -rf /` (this one denies because the unwrap lowercases the wrapper name, the inner `rm -rf /` matches `Bash(rm -rf /*)`, since the matcher itself is case-sensitive). Expected allow: `echo hello && git status`, `echo hello "&& sudo ls"`, `echo 'test; sudo ls'`, `echo '$(sudo rm -rf /)'`, `echo $((1 + 2))`, `echo hello \& sudo ls`, `sudoedit x`, `git status`. Reason names `Bash(sudo *)`.
- 1022 (and 1046-1050): `bash("sudo rm -rf /tmp/x", CC, ["Bash(rm -rf:*)"])` equals `{kind:"deny", reason: USER_DENY_REASON_PREFIX + "Bash(rm -rf:*)"}`; also `ls && rm -rf /tmp/x`.
- 1044-1052 D-DENY-SEGMENTS-1, rule `Bash(rm -rf:*)`, each of `true; rm -rf /tmp/d`, `cd d && rm -rf x`, `` sh -c "rm -rf x" ``, `sudo rm -rf x`, `echo $(rm -rf x)`, `ls\nrm -rf x`, `` ls; rm -rf / "x `` denies on Bash, ctx_execute shell, and ctx_batch `["ls", code]`. Allowed: ctx_batch `["ls -la","echo rm -rf x"]`; ctx_execute `git status && ls`.
- 1617-1622 `Bash(sudo:*)`: `sudo rm -rf /tmp/x` denies with reason `Bash(sudo:*)`; `git status` allowed; ctx_execute shell `sudo ls` deny; python `print('sudo')` deny (code-text), `print('pseudo sudoers')` allow.
- 1648-1651 ctx_batch `["ls","sudo id"]` with `Bash(sudo:*)` deny.
- 901-909, 1173-1190 (size-guess and Codex dump checks through wrappers): `sudo ${CURL}`, `timeout 5 ${CURL}`, `echo url | xargs curl -s`, `bash -c "${CURL}"`, `sh -c "${CURL}"` deny; `zsh -lc "cat big.log"`, `/bin/zsh -lc 'cat big.log'`; rtk rows (1185-1190).
- 1476-1491 D-ASK-1: ask rules `Bash(rm:*)` on `rm -rf /tmp/x` only (plain), no wrapper case.

## 3. Old TS fork (a5e6dd31) and parity with cmgo goldens

- The fork is v1 `1.0.169-lang315.4`. `src/security.ts` has `splitChainedCommands` (174), `extractSubshellCommands` (243), `collectCommandElements` (304), `evaluateCommand` (512), `evaluateCommandDenyOnly` (573), `extractShellCommands` (858). `grep -n -i "sudo|unwrap|nohup" src/security.ts` hits only comments/doc examples. No wrapper unwrap, no `bash -c` handling. (`src/session/extract.ts:488-553` skips `sudo`/`env`/`time`/`nice` only to find the `git` token for session capture, unrelated to rules.)
- So unwrap is a deliberate behaviour change beyond the TS fork, not a parity item. It follows upstream v2 (present since v2.0.0, so already in v2.2.7 and v2.2.20) rather than the fork.
- Goldens in `testdata/golden`: files that contain `sudo`, `bash -c`, `nohup`, `xargs` or `timeout N`: only `hooks-pretooluse.json` and `hooks-capture.json`.
  - `hooks-pretooluse.json` cases with wrapper words (all with rules `Bash(sudo *)` deny, `Bash(git push:*)` ask, `Bash(curl:*)` allow per `internal/routing/golden_test.go:116`): `i=13` `Bash sudo rm -rf /` -> deny `Blocked by security policy: matches deny pattern Bash(sudo *)`; `i=14` `Bash echo ok && sudo ls` -> deny same text; `i=26` ctx_execute shell `sudo ls` (deny in TS; already a known diff `pretooluse:26`, cmgo hook does not deny, `serve` does); `i=29` ctx_batch_execute `sudo id` (known diff `pretooluse:29`). None has a command that a non-sudo rule should match through a wrapper, none has `env`, `bash -c`, `timeout`, `nohup`, `xargs`.
  - Because upstream (and the proposed design) match the ORIGINAL raw text as well as the unwrapped form, cases 13 and 14 keep the same pattern and text. If the design matched only the unwrapped form first, `sudo rm -rf /` would no longer report `Bash(sudo *)` (it would find nothing, since `rm -rf /` does not match `sudo *`), which WOULD break case 13/14. So: check raw/original first (or both), and the reported pattern is the first match in element order.
  - `hooks-capture.json:37` "git env prefix and runner" (`FOO=1 sudo git --no-pager log -n 3`) is session-event capture (`internal/capture/git.go:157` `isRunner`), unrelated.
  - Other hook golden Bash cases (curl, gradlew, mvn, git status, find...) have no wrappers.
- Goldens that would CHANGE: none of the existing ones (if raw is matched too). No `HOOKS-KNOWN-DIFFS.md` / `KNOWN-DIFFS.md` / `V2-KNOWN-DIFFS.md` row mentions sudo-wrapping, unwrap, `env` or `bash -c` (grep). The `KNOWN-DIFFS` rows that mention sudo are `pretooluse:26` and `:29` only (ctx_execute/ctx_batch not a PreToolUse matcher in the TS golden; PR 7b added ask on them).
- Process: `CLAUDE.md` says "Everything else ... matches the TS fork ... byte for byte" and "A test fails if a listed difference goes away". The convention for an extension with no TS case is a `routing:<name>` row in `HOOKS-KNOWN-DIFFS.md` (like `routing:bash-read-guidance`) plus a test in `internal/routing/replay_test.go` in the style of `TestKnownDiffsRowExists` (lines 102-115) that checks the row exists and the extension changes a decision. The 2026-12-04 security spec (line 110) records: "no golden file changes ... recheck if a golden test fails".
- The two specs already name this as out of scope and as upstream parity (A2): `docs/superpowers/specs/2026-12-15-cmgo-upstream-v2220-ask-design.md:35` ("Known limit ... cmgo's matcher does not unwrap sudo, env, bash -c ... so `sudo git push` does not match `Bash(git push *)`. Deny and the Bash route have the same limit today; upstream unwraps (A2)") and line 75 (Not in scope).

## 4. cmgo: where unwrap slots in

### 4.1 Current flow (all in `internal/security`)

Every consumer reduces a command string to a `[]string` of "elements" and then regex-matches each element against compiled rules:

| consumer | file:line | elements source | matches |
|---|---|---|---|
| `CheckCommand` (server deny for ctx_batch, ctx_execute shell, routing hook for ctx_*) | command.go:14 -> `matchCommandLines` (27-32) | `collectCommandElements(cmd)` (195-197), then fallback `lineSegments(cmd)` (lines.go:18) | `matchDeny` (34-45) over `r.bashDeny` |
| `CheckCodeMatch` / `CheckCode` | embedded.go:101-125 | shell: CheckCommand; other languages: `extractShellCommands(code, language)` regex extractor then `matchCommandLines` per embedded command | same |
| `EvaluateCommand` (Bash tool route, `internal/routing/route.go:143`) | evaluate.go:7-30 | `matchCommand` (deny; collectCommandElements only, NO lineSegments fallback) then `els := collectCommandElements(cmd)` at :12 | per file: ask over `bashAsk`, allow over `bashAllow` |
| `AskCommand` / `AskCode` (hook ask for ctx_execute/ctx_batch, route.go:84-103) | ask.go:11, 16-34, 36-52 | `askMatch`: `collectCommandElements` then `lineSegments` fallback | `bashAsk` |
| callers | `internal/routing/route.go:84,87,98,103,143`, `internal/mcpserver/execute.go:143`, `batch.go:66` | | |

`globToRegex` (settings.go:212-228) compiles each rule once; the element is a raw text segment (quotes kept as written, no dequote, no basename). `firstMatch` (evaluate.go:33-40) / `d.re.MatchString(el)`.

### 4.2 Natural insertion points

1. A new pure function in `internal/security` (new file, e.g. `unwrap.go`): `unwrapElement(el string) []string` returning the extra forms of one element (the innermost command text after peeling wrappers, and for `bash -c '<s>'` the elements of `<s>` via `collectElements`/`lineSegments`, recursively with a depth cap). It needs a shell word splitter with quote handling. Reuse candidates in cmgo: `internal/capture/git.go:166 tokenize` (quotes group, backslash literal) and `internal/routing/readguard.go:75 tokenize` (also handles redirects, bails on `$(`/backtick/`<<`). Neither is in `security` (imports would add a `security` -> `capture`/`routing` dependency, `routing` already imports `security`, so cycle risk with routing); a small word splitter in `security` is the cleaner place. Also `isAssignment` (NAME=val) and `baseName` for `/usr/bin/sudo`.
2. Apply it at ONE seam so deny, ask and the fallback share it: the element producers' consumers. Two shapes:
   - (A) Wrap after production: add `func elementsFor(cmd string) []string` that returns `collectCommandElements(cmd)` plus unwrap extras (and the same for `lineSegments(cmd)`), and change the 4 call sites: command.go:21 and :31 (`matchCommand`, `matchCommandLines`), ask.go:37 and :40, evaluate.go:12. Unwrap extras go right after the element they came from, so the first reported pattern stays "element order, raw form first".
   - (B) Put it inside `collectElements` (command.go:199-211) after `els = append(els, seg)`. Not recommended: `TestCollectCommandElementsBaseOrder` (command_test.go:131-149) pins exact lists and `TestNestedSubshellNotExponential` (:151-170) pins counts 31 and 2001; they would have to be rewritten.
3. Do NOT expand for non-shell embedded commands? `extractShellCommands` results flow through `matchCommandLines`/`askMatch`, so they get (A) for free, which is the natural result (a `subprocess.run("sudo git push")` string becomes a command text).
4. `EvaluateCommand` uses `els` also for ALLOW (evaluate.go:12-27): `allAllowed` requires every element to match an allow rule and the returned `allowPat` is the LAST element's rule ("TS reports the last element's allow rule", test `TestEvaluateCommandOneFile` `git status && echo done` -> `Bash(echo:*)`). Extra unwrapped elements would (a) make `allAllowed` stricter, (b) change which pattern is reported as allow. The route only acts on deny and a non-empty-pattern ask (route.go:143-150; allow and default ask fall through), so allow differences are invisible to the hook but visible to `evaluate_test.go`. Upstream reads no allow rules at all. Easiest: keep allow on the old element list, run deny/ask on the extended list (needs `EvaluateCommand` to build two lists).
5. `routeBash` itself (route.go:141-150) needs no change if the unwrap lives in `EvaluateCommand`.
6. The pattern reported by deny (`Blocked by security policy: matches deny pattern <rule>`, route.go:145; `BlockedMessage`) is the rule text only, so unwrap does not alter message format.

### 4.3 Tests that pin current no-unwrap behaviour

I searched `internal/**/*_test.go` for `sudo`, `env `, `bash -c`, `sh -c`, `zsh -`, `nohup`, `xargs`, `timeout N`, `time `, `nice `, `eval ` (excluding unrelated Go `env` map helpers). There is NO test that asserts a wrapped command is not matched by a rule of the inner command. Tests that mention `sudo` only use it as the denied head (`Bash(sudo *)`):

- Pin the element-list shape (would break under shape B only): `internal/security/command_test.go:9-33` (`TestSplitChainedCommands`), `:35-58` (`TestExtractSubshellCommands`), `:131-149` (`TestCollectCommandElementsBaseOrder`), `:151-170` (node counts 31/2001 via `collectCommandElements`).
- Pin allow reporting (affected if allow shares the extended list): `internal/security/evaluate_test.go:14-38` (`git status && echo done` -> allow `Bash(echo:*)`; `git status && rm x` -> ask "").
- Negative rows that must stay negative (unaffected by unwrap because `sudoedit` is a different word and `sudo ls` is not an ask hit): `command_test.go:73` (`sudoedit /etc/hosts` not blocked), `ask_test.go:20` (`sudo ls` with ask rules `git push *`, `gh pr merge:*` gives ""), `settings_test.go:57-58, 211-212` (`sudo *` vs `sudoedit`), `route_test.go:134` (`no policy`).
- Positive rows that rely on seeing `sudo` first and still pass if raw is matched: `command_test.go:72-88`, `embedded_test.go:55-63`, `evaluate_test.go:23-25`, `lines_test.go:37-62`, `route_test.go:122,130,131,261,263`, `readguard_test.go:202` (`cat a.txt && sudo ls` deny), `internal/mcpserver/execute_test.go:114-116`, `batch_test.go:73-75`, `unmeasured_test.go:54-57`, goldens `pretooluse:13,14`. These pass IF the original element text is still matched (upstream does both: raw and unwrapped). They would FAIL if only the peeled form were matched.
- Ask rows that unwrap would newly change (new tests needed): `route_test.go:261` "deny and ask" `sudo ls && git push`; `ask_test.go` cases would gain `sudo git push`, `env FOO=1 git push`, `bash -c 'git push'`, `timeout 5 git push`, `nohup git push` etc. The security spec line 35 should then lose its "known limit" sentence.
- `ctx_batch`/ctx_execute: server-side deny (`mcpserver/batch.go:66`, `execute.go:143`) and the hook-side ask both go through `internal/security`, so one change covers hook Bash route, hook ask, and serve deny.

### 4.4 Does a deny `Bash(sudo *)` still match `sudo ls` after unwrap?

Upstream: yes, because the segment is checked as `[argv0,...args].join(" ")` of the unwrapped command AND as the original `raw` (decide.ts:205), plus the whole text first (decide.ts:133 / 176). It does not match the intermediate peeled forms (see 1.4). cmgo should keep matching the original element first (existing goldens 13/14 depend on it), then the unwrapped forms.

### 4.5 cmgo matching differences that interact with unwrap

- cmgo `globToRegex` is Claude Code semantics: `Bash(x *)` also matches bare `x`; folds case on darwin (`(?is)`); `*` crosses newlines. Upstream's glob matcher is case-sensitive and `x *` does not match bare `x`. So `sudo` alone (cmgo: matches `Bash(sudo *)`; upstream: not). Not a conflict, just a different base.
- cmgo elements are raw text (quotes kept); upstream's unwrapped form is argv dequoted and single-space joined, so `git  push "origin"` becomes `git push origin`. cmgo's `lineSegments` already collapses whitespace but keeps quotes. If unwrap in cmgo keeps the peeled remainder as raw text (cut after the wrapper words), quoting stays as written; if it re-joins argv it gets upstream's behaviour. This affects rules like `Bash(git push origin main)` vs `git push 'origin' main`.
- Leading `NAME=val` prefix: upstream parse drops them from argv (so `FOO=1 git push` is matched as `git push` even with no wrapper). cmgo today matches `FOO=1 git push` against `^git push...` and misses. That is the plain `env`-assignment case and belongs in the same change.

## 5. Related upstream fixes and bugs after the introducing commit

Touching unwrap.ts: only 9fba2c52 (zsh) and 65b0d0e1 (rtk), see 1.9. No later fix to peel logic.
Touching rule matching through unwrap: `bcd29213` (ctx_execute/ctx_batch per segment, linear matcher; DEVIATIONS D-DENY-SEGMENTS-1/-LINEAR-1), `35a67328` ask (#1465), `eae6ff3e` (#1433) and `f313d325` (#1470) code-text matching for non-shell languages (separate from unwrap, but `inlineCodeHit` runs after unwrap in `shellHit`), `95a52b4b` (#1517 head/tail byte counts, shell-dump check, unrelated to rules).
No open follow-up fix found in git history for these upstream gaps, derived from reading (not reproduced):
- outer `bash -c` / intermediate wrappers are not offered to rules (1.4);
- `env -S 'cmd'` payload skipped, `eval`, `nohup`, `exec`, `doas`, `su -c`, `ssh` are not wrappers;
- shells limited to `bash sh zsh` for `-c` (while `isShellLanguage` accepts dash/ksh/fish for the ctx_execute language);
- on a parse error nothing is unwrapped, only `couldMatchRule`.

## Open questions for the design

1. Matching order and reported pattern: copy upstream (original element first, then the fully peeled form) or also match every intermediate peel (`env FOO=1 git push` from `sudo env FOO=1 git push`) and the outer `bash -c ...` text, closing the upstream gaps in 1.4? Intermediate/outer matching changes no existing golden but is a superset of upstream.
2. Which wrappers: exactly upstream's set (sudo env time nice timeout command xargs, rtk proxy/bypass, bash/sh/zsh -c) or add `nohup`, `exec`, `doas`, `setsid`, `stdbuf`, `ionice`, `eval`, `su -c`, dash/ksh/fish? `nohup` and `eval` have no upstream precedent; `eval` takes a string like `-c` and would need the same recursion. Claude Code itself strips a fixed wrapper list when matching its own permission rules (I recall `timeout`, `time`, `nice`, `nohup`, `stdbuf`; not verified here, check Claude Code docs before deciding), so the hook could disagree with the host if lists differ.
3. Shape of the peeled text: keep raw text after the wrapper words (cmgo's element style, quotes as written) or tokenize and re-join argv like upstream (dequoted, basename of argv0 so `/usr/bin/git push` matches `git push`, `NAME=val` prefixes dropped)? Affects exact-match rules.
4. Which rule kinds: deny and ask (shared matcher upstream) certainly; allow? Upstream does not read allow. cmgo `EvaluateCommand` computes allow over the same element list, and the extra elements change `allAllowed` and the reported allow pattern (`TestEvaluateCommandOneFile`). Options: leave allow on the old list; or drop allow in EvaluateCommand since routeBash ignores it (the only observable output is `decision=="ask" && pattern != ""` and deny).
5. Where it applies: Bash route (`EvaluateCommand`), hook ask (`AskCommand`/`AskCode`), server deny (`CheckCommand`/`CheckCodeMatch`, ctx_batch, ctx_execute) all go through `internal/security`, so one seam covers all; confirm that is wanted (upstream: yes for all deny and ask routes, and ctx_execute non-shell languages stay on code-text matching with no unwrap).
6. Line fallback: should `lineSegments` pieces also be unwrapped (so `# don't\nsudo git push` is still caught)? `EvaluateCommand` currently has no fallback at all (TS parity), keep that.
7. Parse failure behaviour: upstream does not unwrap if the shell parse fails (only the could-match scan). cmgo has no parser; define what an unterminated quote or an unknown wrapper shape does (upstream: leave as-is = the safe side for deny, silently allows for a wrapper hiding a command). Depth cap: upstream 32.
8. Parity bookkeeping: add a `routing:wrapper-unwrap` row to `HOOKS-KNOWN-DIFFS.md` plus a `TestKnownDiffsRowExists`-style test (no existing golden changes if the original text is matched first), update CLAUDE.md "TS fork byte for byte" wording, and remove the "known limit" in `docs/superpowers/specs/2026-12-15-cmgo-upstream-v2220-ask-design.md:35,75`.
9. Should unwrap also feed the non-rule checks upstream runs on the unwrapped list (curl/wget/build redirects `curlCheck`, `buildTool`, Bash read guidance, `isStructurallyBounded`)? That is a larger change than rule matching; the question asked only about Bash(...) rules.
10. Case: upstream lowercases the wrapper name but matches rules case-sensitively; cmgo folds case on darwin. Decide whether wrapper detection is case-insensitive on all OSes (upstream: yes).
