# cmgo upstream sync PR 1: security fixes: design

Date: 2026-12-04. Status: decisions approved by the owner in a grilling session (Q1-Q31). This spec covers PR 1 of 6 in the upstream v2 sync.

## 0. Context

Upstream `mksglu/context-mode` is now v2.2.7 (`593777a`, Elastic-2.0). It rewrote the 1.0.169 code that cmgo ports. The owner chose to port what cmgo lacks, for Claude Code on macOS only, in six stacked PRs. This is the first one: security bugs that v2 fixed and cmgo still has.

Inputs:
- Gap reports: `docs/superpowers/research/2026-12-04-upstream-v2/gap-core.md` (C ids), `gap-hooks.md` (H ids), `gap-tools.md` (T ids). They come from code reading.
- Every item below was reproduced with a failing Go test on 2026-12-04, before this spec was written. The repro tests are `internal/security/gap_repro_test.go`, `internal/security/gap_control_repro_test.go` and `internal/fetch/gap_repro_test.go`, in the worktree `.claude/worktrees/agent-a4fd6c250f823853c`. Use them as the RED step.

Refs: `U:` is upstream v2.2.7 `src/core/` (scratch clone, see §6). `TS:` is the TS fork at `a5e6dd31`. `CC:` is Claude Code's permissions doc, https://code.claude.com/docs/en/permissions, as read on 2026-12-04.

**Rule for permission rules:** the deny and allow rules belong to Claude Code. Where cmgo, TS and v2 disagree with CC, CC wins (owner decision Q30). A rule that cmgo matches differently from CC does not protect what the owner thinks it protects.

## 1. Scope

| ID | Fix | Code | Inherited from TS |
|---|---|---|---|
| C2 | Bash glob: only a trailing `:*` is a prefix rule; any other `:` is literal | `internal/security/settings.go:189-201` (globToRegex) | yes (`TS: security.ts:69-90`) |
| C2b | Bash glob: a trailing ` *` also matches the bare command (`Bash(ls *)` matches `ls`) | same | yes |
| C3 | Bash glob: `*` (and `?`) cross newlines; same for the embedded-shell extractors | `settings.go:189-201`, `internal/security/embedded.go` (`.*?` extractors) | yes |
| C4 | Read rules: `//abs`, `~/x`, `./x`, `/x` (settings-source relative), and un-anchored patterns matching at any depth in deny | `settings.go:209-237` (fileGlobToRegex), `readpath.go:46-60` | yes |
| C5 | SSRF list: add ranges and IPv4 embedded in NAT64/6to4 | `internal/fetch/ip.go:17-40` | yes (`S:3244-3286`) |
| C6 | Fetch sends a cmgo User-Agent and `Accept: */*` | `internal/fetch/fetch.go` | no (Go port lost undici's headers) |
| C7 | Path containment: a non-existing path is checked through its nearest existing ancestor's realpath | `internal/security/readpath.go:77-93` | yes |
| C8 | Settings parse: strip a UTF-8 BOM before JSON decode | `settings.go:130` (parseSettingsFile) | yes |
| H17 | WebFetch to `claude.ai`, `claude.site`, `claudeusercontent.com` (or a subdomain) is never redirected | `internal/routing/route.go:63-70` | yes |

Out of PR 1, with reasons:
- **C1** (Bash deny rules matched against the whole code of `ctx_execute` in every language): dropped (Q29). A replay of the owner's 9 global Bash deny rules over 899 past `ctx_*` calls (363 non-shell) found 0 hits, both under C1 and under today's check. CC itself does not apply Bash rules to MCP tool code. A future rule like `Bash(*secret*)` would add false positives. The C3 newline fix still reaches embedded shell calls (`os.system(...)` and others), which cmgo already checks.
- **C9** `PYTHONUTF8=1`: already set (`internal/executor/env.go:80`).
- **C16** settings backup: `cmgo install` already keeps the first original as `<file>.cmgo-bak` (`internal/install/install.go:187-199`).
- **H10** deny checks on `ctx_*` tools: already server-side (`mcpserver/execute.go:60`, `batch.go:179`, `executefile.go:43`).

## 2. Bash rules (C2, C2b, C3)

CC semantics, which the new `globToRegex` follows:
- `*` matches any text, newlines included. `?` matches one character, a newline included.
- `:*` is special only at the end of the pattern. `Bash(git:*)` means the head `git`, then end of text or whitespace and anything after it. In `Bash(git:* push)` or `Bash(curl http://x*)`, every `:` is a literal.
- A pattern ending in ` *` (a space and a sole trailing wildcard) also matches the bare head: `Bash(ls *)` matches `ls` and `ls -la`. It does not match `lsof`.
- Matching stays case-folded wherever cmgo folds today.

Implementation: compile with `(?s)` (`(?is)` when folding). Take the prefix-rule branch only when `strings.HasSuffix(glob, ":*")`. Compile both `head:*` and `head *` to `^head(\s.*)?$`. Apply the same `(?s)` to the extractor regexes in `embedded.go`, so `os.system("rm -rf x\n y")` against `Bash(rm *)` is blocked.

The existing hand-ported cases in `settings_test.go` (`TestGlobToRegex`, including `tree:*`) must still pass unchanged.

## 3. Read rules (C4, C7)

CC uses gitignore syntax for `Read(...)`:

| Pattern | Meaning |
|---|---|
| `//path` | absolute path `/path` |
| `~/path` | `$HOME/path` |
| `/path` | relative to the settings file's base: the project dir for project and local settings, `~/.claude` for user settings |
| `./path`, `path` | relative to the project dir |
| bare name (`.env`) or `**/x` in deny | any depth under the base |
| `src/**` in deny | any depth (CC); in allow, only `<project>/src` |

`*` and `?` never match `/`; `**` matches across dirs; `**/` matches zero or more dirs.

Implementation:
- `fileRules` keeps which settings file each rule came from, so `/path` can resolve against its base.
- Anchors are expanded to an absolute glob before compiling. Policy already holds home and project dir.
- Matching runs against the same candidates as today: raw, project-resolved, realpath.
- **C7:** `isPathInsideProject` walks up from a path that does not exist to its nearest existing ancestor, takes that ancestor's realpath, and compares by path components, never by string prefix. A path whose ancestor cannot be resolved is outside the project.

One existing test changes meaning: the case expecting `.env` not to match `src/.env` in deny. It becomes a match, per CC. Update it, and note the change in the commit.

Scope: these rules gate `ctx_execute_file` (`CheckReadPath`). Hook-side routing does not use them. Claude Code enforces `Read` rules on its own Read tool.

## 4. Fetch (C5, C6)

### C5
Changes to `ClassifyIP`:

| Range | Class |
|---|---|
| `100.64.0.0/10` (includes `100.100.100.200`), `198.18.0.0/15`, `::/96` (IPv4-compatible), `64:ff9b:1::/48`, `fec0::/10` | **private**: blocked only in strict mode (Q28: strict stays opt-in via `CMGO_FETCH_STRICT=1`) |
| `64:ff9b::/96` (NAT64) and `2002::/16` (6to4) | classified by the IPv4 address they carry, with the IPv4 rules; for example, `64:ff9b::a9fe:a9fe` is always blocked like `169.254.169.254` |
| `240.0.0.0/4`, `::ffff:a.b.c.d` | already blocked; no change |

Fake-IP exemption (Q31, as `U: D-SSRF-FAKEIP-1`): in strict mode, a `198.18/15` answer is allowed when the host is a name, not an IP literal. Proxies such as Clash and Mihomo in TUN mode answer every name with an address from this pool. An IP literal in `198.18/15` stays blocked in strict mode. Read v2's exact rule in `U: sandbox/fetch.ts` before implementing, and keep cmgo's dial-time check per hop.

### C6
- Set `User-Agent: cmgo/<buildinfo.Version()>` and `Accept: */*` on every request, redirect hops included.
- Do not put a repo URL or anything user-specific in the UA. The repo is private, and the UA goes to every fetched host.
- Error text is unchanged. v2's "Fetch failed: 403 from <host>" wording belongs to the `ctx_index` surface in PR 2 and PR 3.

## 5. Settings parse and WebFetch (C8, H17)

- **C8:** `parseSettingsFile` strips a leading UTF-8 BOM (`EF BB BF`) before decoding. Malformed JSON stays fail-open with a warning, as today; Q26/H11 kept hook failures silent. A fail-closed switch is not in this PR (see §8).
- **H17:** in `route.go`, the WebFetch case returns no decision when the URL's host equals or ends in `.` + one of `claude.ai`, `claude.site`, `claudeusercontent.com` (`U: contracts/constants.ts:351-352`). Parse with `net/url`. A URL that does not parse keeps today's behavior.

## 6. Testing and evidence

- **TDD:** start from the repro tests (RED), rename them into the package's normal test files, then fix.
- Each row of §2-§5 gets at least one positive and one negative case.
- C2b and C4 need cases that pin CC semantics: `Bash(sudo *)` vs bare `sudo` blocked and vs `sudoedit` allowed; `.env` at depth 2 denied; `src/**` in allow vs `other/src/x` not allowed.
- **Goldens:** no golden file changes (checked 2026-12-04: `hooks-pretooluse.json` only uses `Bash(sudo *)`, single line). Add one entry per deliberate divergence from TS to `testdata/golden/KNOWN-DIFFS.md`, for traceability: C2, C2b, C3, C4, C5, C7, C8. Add an H17 entry to `HOOKS-KNOWN-DIFFS.md`. Each entry records that no golden currently exercises the case.
- **Hook path:** `internal/security` and `internal/routing` are linked into `cmgo-hook`. The PR body carries `python3 -I bench/hook-latency.py bin/cmgo-hook`; take it when the 1-minute load average is under 5. `internal/fetch` is not hook-reachable. `hookcmd` must still not import `mcpserver`, `executor` or `fetch`.
- The PR body also carries the standard evidence: `gofmt -l .` (empty), `go vet ./...`, `go test ./... -count=1`, and the `-race` tail.
- v2 source for reading the exact rules: shallow clone of tag `v2.2.7` into a scratch dir. Never run npm or node there for this PR.

## 7. Rollout

No schema change and no `cmgo install` needed. After merge, on owner request: `go install ./cmd/...` from a clean worktree, then `cmgo doctor`. New hook processes pick the fix up at once. Running `serve` processes keep the old `ctx_execute_file` and fetch behavior until `/mcp` reconnects or a new session starts.

## 8. Open question for the owner

- **C8 fail-closed switch:** v2 has `CONTEXT_MODE_REQUIRE_SECURITY=1`: when a settings file cannot be parsed, every PreToolUse is denied. Default in this spec: not added (YAGNI; the BOM case, the only one seen in practice, is fixed). Add it only if the owner asks.
