# Repro of gap-core C2-C8

Worktree: /Users/lang/GolandProjects/github.com/lang315/context-mode-go/.claude/worktrees/agent-a4fd6c250f823853c
(branch worktree-agent-a4fd6c250f823853c at 15a6944; upstream-v2-security is checked out in the main checkout, only +1 docs commit f72ccbe, code identical).
Repro files (uncommitted):
- internal/security/gap_repro_test.go, internal/security/gap_control_repro_test.go
- internal/fetch/gap_repro_test.go
Run: `go test ./internal/security ./internal/fetch -run Repro -v -count=1`
Paths: upstream = scratchpad/upstream-v2/src/core; TS = /Users/lang/GolandProjects/github.com/lang315/context-mode @ a5e6dd31.

Claude Code docs (code.claude.com/docs/en/permissions, fetched 2026-12-04):
- Bash: `*` = any text. Trailing ` *` (space + sole wildcard) also matches the bare command (`ls *` matches `ls`). `:*` suffix = same as trailing ` *`. "The `:*` form is only recognized at the end of a pattern. In `Bash(git:* push)` the colon is a literal." Compound commands split on `&& || ; | |& &` and newlines. Docs call arg-constraining patterns (curl URL) fragile. Docs do not say whether `*` crosses newlines.
- Read/Edit: gitignore syntax. `//path` absolute; `~/path` home; `/path` relative to settings source (project/local = primary working dir, user = ~/.claude); `path` or `./path` relative to cwd. Bare filename or `**/x` matches any depth in deny/ask; `src/**` matches any depth in deny/ask but only `<cwd>/src` in allow.

## C2 colon in Bash glob: CONFIRMED
- Test: `Bash(curl http://evil*)` vs `curl http://evil.com` -> `blocked=false`; also `git push origin:feature*`, `*host:8080*` all not blocked. Control `ls:*` works.
- Cause: settings.go:190 `strings.Cut(glob, ":")` on first colon anywhere. Inherited: TS security.ts:69-90 (`indexOf(":")`), yes.
- v2: user-deny.ts commandStarts (`PREFIX_RULE = ":*"`, `glob.endsWith`), only a trailing `:*` is special, every other `:` literal. Trailing `:*` = head then end-of-text or whitespace (` \t\n\r`).
- Claude Code: agrees with v2 (colon only special as trailing `:*`). cmgo differs.
- Note: CC also makes `Bash(ls *)` match bare `ls`; neither cmgo (`^ls .*$`) nor v2 does. Extra small gap, deny `Bash(sudo *)` vs bare `sudo`.
- Fix: in globToRegex, treat as prefix rule only if `strings.HasSuffix(glob, ":*")`. Change `tree:*` path to `^tree(\s.*)?$` (same as today).

## C3 `*` does not cross newline: CONFIRMED (narrower than reported)
- Tests: `Bash(*secret*)` vs `echo a\nb secret` blocked (splitChainedCommands splits on newline, saves it). `rm "a\nb"` vs `Bash(rm *)` -> blocked=false. Python `os.system("rm -rf x\n y")` with `Bash(rm *)` -> embedded blocked=false. Control without the newline: blocked=true both, so newline is the cause.
- Inherited: yes. TS convertGlobPart `.*` without `s` flag (security.ts:55-60,69-90); JS `.` stops at \n too.
- v2: user-deny.ts matchStarts header: "Command mode: * is any run of chars (newlines too)"; `star` token has no newline exclusion; `?` also any char in command mode.
- Claude Code: not documented for `*`; CC splits on newlines as separators. v2 direction (cross newlines) is the safe one for deny; agree in effect.
- Fix: prefix `(?s)` in globToRegex (settings.go:189-201), `(?is)` when folding. Also embedded.go extractor regexes `.*?` (q2/q3) have same limit.

## C4 Read anchors `//`, `~/`, `./`: CONFIRMED
- Tests (project under t.TempDir):
  - `Read(//<abs>/abs/**)` deny, CheckReadPath(abs file) -> err=nil (allowed)
  - `Read(./secrets/**)` deny, abs path and relative `secrets/k.txt` -> err=nil (allowed)
  - allow `Read(~/ok/**)` for a file under HOME outside project -> boundary error (allow not honoured)
  - `Read(~/.ssh/**)` deny with project=home, `.ssh/id` -> err=nil
- Cause: fileGlobToRegex (settings.go:209-237) matches glob literally against candidates raw/project-resolved/realpath (readpath.go:46-60); no anchor expansion. Inherited from TS security.ts:101-135 / evaluateFilePath: yes.
- v2: user-deny.ts matchPath (lines ~196-215): `./x` -> relative(projectDir, abs) must not be ""/".."/absolute, globMatch(rest, rel); `//x` -> strip one `/`, match abs; `~/x` -> HOME + rest; else glob matched against abs path as written. `*`/`?` never match `/`; `**` anything; `**/` zero or more dirs. v2 is deny-only here (no allow list).
- Claude Code: `//`, `~/` agree with v2. `./path` in CC = relative to cwd (v2: projectDir; ok). Differences where v2 AND cmgo diverge from CC: `/path` = settings-source-relative (neither implements; cmgo treats it as absolute, v2 as absolute-as-written); bare `.env` and `src/**` in deny/ask match at any depth (gitignore) in CC, but cmgo's own test `.env` vs `src/.env` expects false and v2 matches only abs-as-written. So a CC-faithful fix is bigger than v2's: for deny, un-anchored patterns should match at any depth under project.
- Scope: used only for ctx_execute_file (CheckReadPath) boundary allow + Read deny. Hook-side routing does not reach it (see below).
- Fix size M: expand anchors before compile (needs home + project in Policy; Policy has both).

## C5 SSRF ranges: CONFIRMED (policy choice aside)
- Test ClassifyIP blocked=false for: `64:ff9b::a9fe:a9fe`, `2002:a9fe:a9fe::`, `100.100.100.200`, `198.18.0.1`, `fec0::1`, `::169.254.169.254`, `64:ff9b:1::1`. Already blocked: `240.0.0.1`, `::ffff:169.254.169.254`.
- Inherited: yes, TS classifyIp S:3244-3286 same set.
- v2: fetch.ts:20-37 PRIVATE_RANGES (adds 100.64/10, 198.18/15, 240/4, ::/96, 64:ff9b:1::/48, fec0::/10; these are blocked always in v2 because v2 also blocks RFC1918 by default), 179-190 embeddedIpv4 (64:ff9b::/96 and 2002::/16 carried IPv4 checked against the same list), checkAddress runs per address per hop. Also D-SSRF-FAKEIP-1 pool exception (198.18/15 allowed behind a Fake-IP resolver, #1403): blocking 198.18/15 unconditionally in cmgo breaks Clash/Mihomo users; make it strict-only or skip.
- Claude Code: n/a (not a permission rule).
- Fix: ClassifyIP (ip.go:17-40) + embedded IPv4 recursion. Note 100.64/10 and 198.18/15 are "private-ish": suggest classifying them as `private` (strict-only) except IMDS-bearing 100.100.100.200? Owner decision.

## C6 Fetch User-Agent: CONFIRMED
- Test: httptest server returning 403 saw `UA="Go-http-client/1.1" Accept=""`, error `HTTP 403`.
- Inherited: no. TS used undici fetch with default `node` UA headers (S: fetch call; v1 sent undici UA + `accept: */*`); the Go port lost that. Cannot cite exact TS line without more reading; not verified.
- v2: fetch.ts:73-88 baseHeaders `user-agent: context-mode/<ver> (+repo)`, `accept: */*`; error names host (`Fetch failed: 403 from <host>...`).
- Golden impact: fetch_test.go:103-104 expects `HTTP 404`/`HTTP 302`; mcpserver/fetchindex_format_test.go:83,100 use `HTTP 404`. Changing error text touches those and needs a KNOWN-DIFFS entry only if goldens cover it (they do not appear to; tools.json not checked for HTTP text). Header-only change affects no golden.

## C7 symlink containment for non-existing paths: CONFIRMED (low impact)
- Test: `proj/link/new.txt`, `link -> outside tempdir`, CheckReadPath -> err=nil (allowed). Control: existing `link/e.txt` blocked.
- Cause: readpath.go:77-93 does realpath compare only if both exist. Inherited: yes, TS security.ts:686-730 (comment at ~726 "file does not exist yet / realpath failed — lexical decision stands").
- v2: execute.ts:85-97 fileError walks up to nearest existing ancestor (`while (!existsSync(dir) && dirname(dir) !== dir) dir = dirname(dir)`), then contain.ts isInside: realpath both, compare by path components (never string prefix); a path that cannot be realpath'd -> false.
- Claude Code: n/a.
- Impact: code gets CTX_FILE pointing outside; file does not exist, so reading yields nothing, but code could create it (ctx_execute can write anyway). Low.
- Fix: in isPathInsideProject, EvalSymlinks the nearest existing ancestor of lexical.

## C8 settings parse failure fail-open / BOM: CONFIRMED
- Test: file with UTF-8 BOM + valid deny -> `blocked=false`, warn `invalid character '﻿'`. Malformed JSON -> blocked=false (fail-open), no switch.
- Inherited: partly. TS JSON.parse also fails on a BOM (security.ts:331,444 parse raw; v2 added hostText for this, D-WIN-BOM-1). Fail-open is TS behavior; REQUIRE_SECURITY switch exists in v1 (#468) per gap doc, not verified in a5e6dd31 here.
- v2: user-deny.ts readOne uses hostText (strip BOM, CRLF->LF; ops/host-text.ts:25-28); readOne returns `bad` on any read error other than ENOENT or bad shape; decide.ts:62-70 denies all PreToolUse when CONTEXT_MODE_REQUIRE_SECURITY=1 else warns and uses [] .
- Claude Code: n/a. (CC itself tolerates BOM? unverified.)
- Fix: strip BOM in parseSettingsFile (S); optional env fail-closed (S, touches hook path).

## Golden / KNOWN-DIFFS impact (all items)
- testdata/golden/*: only hooks-pretooluse.json references deny (`Bash(sudo *)`, no colon, no newline, single line); no change expected for any of C2-C8. internal/security tests are hand-ported TS cases (settings_test.go TestGlobToRegex incl. `tree:*`) not golden files: still pass under the C2/C3 fixes; add new cases.
- C6 error-text change would touch fetch_test.go:103-104 and mcpserver/fetchindex_format_test.go:83,100 (unit tests) ; add an entry to testdata/golden/KNOWN-DIFFS.md only if a golden covers HTTP status text (not found in this check).
- Intentional divergences from TS (C2, C3, C4, C5, C7, C8) should each be listed in KNOWN-DIFFS.md as cmgo-fixes for traceability even if no golden fails.

## Hook-path reachability (hook latency bench)
- `go list -deps ./cmd/cmgo-hook` includes internal/security, NOT internal/fetch. So C2, C3, C4, C7, C8 changes in internal/security are reachable from the hook binary (pretooluse deny); run `python3 -I bench/hook-latency.py bin/cmgo-hook`. Regex compile is per rule, `(?s)` is free; anchor expansion adds negligible work. C5, C6 (internal/fetch) not reachable: no hook bench.
