# cmgo upstream sync PR 1: security fixes: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fix the permission-rule matching, SSRF, fetch-header and WebFetch-routing bugs C2-C8 and H17, which upstream v2 fixed and cmgo inherited from TS 1.0.169.

**Architecture:** All changes are local to `internal/security`, `internal/fetch` and `internal/routing`. There is no schema change, no new package and no new dependency. Bash globs and Read globs keep their current compile-once-per-settings-file cache. Read-rule anchors are expanded to absolute globs when a settings file is parsed.

**Tech Stack:** Go (stdlib `regexp`, `net`, `net/url`, `path/filepath`).

**Spec:** `docs/superpowers/specs/2026-12-04-cmgo-upstream-security-design.md`. Read §1-§5 before Task 1. Its §3 table is the Read-rule semantics. CC (Claude Code permissions doc) is the arbiter.

## Global Constraints

- Branch `upstream-v2-security`. Commits in English. End each message with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- `gofmt -l .` prints nothing. `go vet ./...` is clean. Imports: stdlib, blank line, module imports.
- `internal/hookcmd` and anything it reaches must not import `mcpserver`, `executor` or `fetch`. Check with `go list -deps ./cmd/cmgo-hook`.
- No golden file changes. If a golden test fails, stop and report; do not regenerate goldens.
- Never run `go install`, `cmgo install` or `cmgo import`, and never touch the real `~/.claude`.
- Bash `?` stays literal. Bash `*` crosses newlines. Only a trailing `:*` is special.
- The User-Agent carries no URL and nothing user-specific.
- The RED inputs are `go test -tags repro ./internal/security ./internal/fetch -run Repro`. Today they fail 7 tests. Each task replaces its repro test with spec-conformant tests in the normal test files. Task 8 deletes the three `*_repro_test.go` files.

## Review Focus

1. **A single-slash absolute Read rule (`Read(/Users/x/**)`) now means "relative to the settings file's base" (CC).** A rule written that way stops matching an absolute path. Task 2 pins this with a test, and the PR body must say it.
2. **`Bash(ls *)` must not match `lsof` or `ls-foo`.** Only whitespace or end of text may follow the head. This is pinned in Task 1.
3. **A deny rule `.env` now matches `<project>/a/b/.env`.** The existing test at `readpath_test.go:109`, which asserts the opposite, must be changed, not deleted. This is pinned in Task 2.
4. **The fold on darwin applies to the expanded prefix too.** A rule `Read(~/.SSH/**)` must deny `~/.ssh/id`. This is pinned in Task 2.
5. **The Fake-IP probe must not run when strict mode is off, and must run at most once per Fetcher.** A non-strict fetch must never pay its 1500 ms timeout. This is pinned in Task 5.

---

### Task 1: Bash glob semantics (C2, C2b, C3)

**Files:**
- Modify: `internal/security/settings.go:187-206` (`globToRegex`; `convertGlobPart` is unchanged)
- Modify: `internal/security/embedded.go:11-14` (`q2`, `q3`)
- Test: `internal/security/settings_test.go`, `internal/security/embedded_test.go`

**Interfaces:**
- Produces: `globToRegex(glob string, fold bool) *regexp.Regexp`, unchanged signature.

- [ ] **Step 1: Write the failing tests** in `settings_test.go`:

```go
func TestGlobToRegexCC(t *testing.T) {
	for _, c := range []struct {
		glob, cmd string
		want      bool
	}{
		{"curl http://evil*", "curl http://evil.com", true},    // C2: inner colon is literal
		{"git push origin:feature*", "git push origin:feature1", true},
		{"*host:8080*", "curl host:8080/x", true},
		{"git:push*", "git push", false},                       // no longer a prefix rule
		{"tree:*", "tree", true}, {"tree:*", "tree -L 2", true}, {"tree:*", "treex", false},
		{"ls *", "ls", true}, {"ls *", "ls -la", true},         // C2b
		{"ls *", "lsof", false}, {"ls *", "ls-foo", false},
		{"sudo *", "sudo", true}, {"sudo *", "sudoedit x", false},
		{"rm *", "rm \"a\nb\"", true},                          // C3: * crosses newline
		{"*secret*", "echo a\nb secret", true},
		{"echo ?", "echo a", false}, {"echo ?", "echo ?", true}, // ? stays literal
	} {
		if got := globToRegex(c.glob, false).MatchString(c.cmd); got != c.want {
			t.Errorf("globToRegex(%q).Match(%q) = %v, want %v", c.glob, c.cmd, got, c.want)
		}
	}
	if !globToRegex("ls *", true).MatchString("LS\n-la") {
		t.Error("fold + newline: want match")
	}
}
```

In `embedded_test.go`, add `TestEmbeddedMultiline`. Use a deny `Bash(rm *)` with the existing helpers. `p.CheckCodeMatch("python", "import os\nos.system(\"rm -rf x\n y\")")` must return `blocked == true` and `cmd == "rm -rf x\n y"`.

- [ ] **Step 2: Run** `go test ./internal/security -run 'TestGlobToRegexCC|TestEmbeddedMultiline' -count=1`. Expected: FAIL on the C2, C2b and C3 rows.

- [ ] **Step 3: Implement** the new `globToRegex`:
- The prefix-rule branch is taken only when `strings.HasSuffix(glob, ":*")`. The head is `glob[:len-2]`.
- `else if strings.HasSuffix(glob, " *")`: the head is `glob[:len-2]`.
- Both branches give `^` + `convertGlobPart(head)` + `(\s.*)?$`. Otherwise use `^` + `convertGlobPart(glob)` + `$`.
- Prefix `(?s)`, or `(?is)` when `fold`.
- Rewrite the doc comment: it is no longer a straight port of security.ts. Cite spec §2.
- In `embedded.go`, put `(?s)` at the start of `q2` and `q3` as a non-capturing flag group, e.g. `(?s:'(.*?)'|"(.*?)")`, so the capture group numbering is unchanged.

- [ ] **Step 4: Run** `go test ./internal/security -count=1`. Expected: PASS, including the existing `TestGlobToRegex`.

- [ ] **Step 5: Commit**: `fix(security): Bash rules follow Claude Code glob semantics (C2, C2b, C3)`.

### Task 2: Read-rule anchors and settings BOM (C4, C8)

**Files:**
- Modify: `internal/security/settings.go` (`Policy`, `NewPolicy`, `NewPolicyDir`, `settingsPaths`, `rules`, `parseSettingsFile`)
- Create: `internal/security/readglob.go`
- Test: `internal/security/readglob_test.go`, `internal/security/readpath_test.go`, `internal/security/settings_test.go`

**Interfaces:**
- Produces: `expandReadGlob(glob, base, project, home string, deny bool) string`. It returns an absolute glob, or `""` when the glob cannot be anchored (an empty project for a relative glob). A `""` rule is skipped.
- Produces: `Policy.home string`.
- Produces: `parseSettingsFile(path, base, project, home string) (*fileRules, error)`.
- `fileRule.glob` keeps the text as written; it appears in deny messages. `fileRule.re` is compiled from the expanded glob with the unchanged `fileGlobToRegex`.

- [ ] **Step 1: Write the failing tests.**

`readglob_test.go`, table `TestExpandReadGlob` with `base="/B"`, `project="/P"`, `home="/H"`:

| glob | deny | want |
|---|---|---|
| `//abs/**` | true | `/abs/**` |
| `~/.ssh/**` | true | `/H/.ssh/**` |
| `/x/**` | true | `/B/x/**` |
| `./secrets/**` | true | `/P/secrets/**` |
| `.env` | true | `/P/**/.env` |
| `src/**` | true | `/P/**/src/**` |
| `**/.env*` | true | `/P/**/.env*` |
| `src/**` | false | `/P/src/**` |
| `*` | false | `/P/*` |
| `.env` (project `""`) | true | `""` |

`readpath_test.go`, `TestReadAnchorsCC`. Use a real temp project and home:
- `Read(//<project>/abs/**)` denies `<project>/abs/a.txt`.
- `Read(./secrets/**)` denies both `secrets/k.txt` and its absolute form.
- An allow `Read(~/ok/**)` lets `<home>/ok/f.txt` pass the boundary.
- A deny `Read(~/.ssh/**)` in the global settings denies `<home>/.ssh/id` when project = home.
- A deny `Read(.env)` denies `<project>/a/b/.env`.
- On darwin, `Read(~/.SSH/**)` denies `<home>/.ssh/id`.
- A single-slash rule `Read(/` + project + `/abs/**)` written in project settings does **not** deny `<project>/abs/a.txt`, because `/x` is base-relative.

Change the existing tests that encoded the old semantics:
- `readpath_test.go:103`: write the absolute rule as `Read(/` + project + `/secrets/key)`, i.e. with a `//` prefix.
- `readpath_test.go:109`: now expect the deny message for `filepath.Join(project, ".env")`.
- Keep the comment, reworded to say why.

`settings_test.go`, `TestParseSettingsBOM`: a file of `"\xef\xbb\xbf"` + `{"permissions":{"deny":["Bash(sudo *)"]}}` gives `p.CheckCommand("sudo ls")` blocked, and nothing is written to the warn buffer.

- [ ] **Step 2: Run** `go test ./internal/security -count=1`. Expected: FAIL in the new tests and the two changed ones.

- [ ] **Step 3: Implement.**
- `expandReadGlob` per spec §3. The un-anchored deny form is `project + "/**/" + glob`; `fileGlobToRegex` turns `**/` into `(.*/)?`, which also covers depth 0. A glob that already starts with `**/` is joined as `project + "/" + glob`.
- `Policy` gets `home`. `NewPolicyDir` sets it from `os.UserHomeDir()`; `NewPolicy` sets it to its `home` argument.
- `settingsPaths` returns `[]struct{ path, base string }`: base `p.projectDir` for both project files, `p.claudeDir` for the global one.
- `rules` passes `base`, `p.projectDir` and `p.home` to `parseSettingsFile`.
- `parseSettingsFile` drops a leading `"\xef\xbb\xbf"` before `json.Unmarshal`. It compiles Read rules from the expanded glob, deny with `deny=true`, allow with `deny=false`.
- Update the TS-port comments to name the divergence (spec §3, §5).

- [ ] **Step 4: Run** `go test ./internal/security ./internal/mcpserver ./internal/routing -count=1`. Expected: PASS.

- [ ] **Step 5: Commit**: `fix(security): Read rule anchors per Claude Code, strip settings BOM (C4, C8)`.

### Task 3: Containment of paths that do not exist yet (C7)

**Files:**
- Modify: `internal/security/readpath.go:77-93` (`isPathInsideProject`)
- Test: `internal/security/readpath_test.go`

**Interfaces:**
- Produces: `realpathNearest(p string) string`. It returns the realpath of `p`'s nearest existing ancestor, joined with the components below it that do not exist.

- [ ] **Step 1: Write the failing test** `TestBoundaryNonExistingViaSymlink`:
- With `<project>/link` → outside temp dir, `CheckReadPath("<project>/link/new.txt")` returns the boundary error, which starts with `File access blocked: "`.
- `CheckReadPath("<project>/sub/new.txt")`, where `sub` does not exist, returns nil.

- [ ] **Step 2: Run** `go test ./internal/security -run TestBoundaryNonExistingViaSymlink -count=1`. Expected: FAIL on the first assertion.

- [ ] **Step 3: Implement.** After the lexical `within` check:
- If `EvalSymlinks(root)` fails, keep today's behavior (return true).
- Otherwise return `within(realRoot, realpathNearest(lexical), fold)`.
- `realpathNearest` walks `filepath.Dir` upward until `EvalSymlinks` succeeds, then appends the unresolved tail with `filepath.Join`.

- [ ] **Step 4: Run** `go test ./internal/security -count=1`. Expected: PASS.

- [ ] **Step 5: Commit**: `fix(security): check symlink escape for paths that do not exist yet (C7)`.

### Task 4: SSRF ranges (C5)

**Files:**
- Modify: `internal/fetch/ip.go:12-37` (`ClassifyIP`)
- Test: `internal/fetch/ip_test.go` (add to the existing file, or create it if absent)

**Interfaces:**
- Produces: `ClassifyIP(ip net.IP) (blocked, private bool)`, unchanged signature.

- [ ] **Step 1: Write the failing test** `TestClassifyIPv2Ranges`, table `ip → blocked, private`:

| ip | blocked | private |
|---|---|---|
| `64:ff9b::a9fe:a9fe` | true | false |
| `2002:a9fe:a9fe::` | true | false |
| `::169.254.169.254` | true | false |
| `64:ff9b::a00:1` (10.0.0.1) | false | true |
| `100.64.0.1`, `100.100.100.200` | false | true |
| `198.18.0.1`, `198.19.255.255` | false | true |
| `fec0::1`, `64:ff9b:1::1` | false | true |
| `::` | true | false |
| `::1` | false | true |
| `100.128.0.1`, `198.20.0.1`, `8.8.8.8`, `64:ff9b::808:808` | false | false |

- [ ] **Step 2: Run** `go test ./internal/fetch -run TestClassifyIPv2Ranges -count=1`. Expected: FAIL.

- [ ] **Step 3: Implement.**
- In the IPv4 branch, add `100.64/10` (`a == 100 && b&0xc0 == 64`) and `198.18/15` (`a == 198 && b&0xfe == 18`) to the private case.
- In the IPv6 branch, before the existing switch, handle the carried IPv4:
  - `64:ff9b::/96` (first 12 bytes `00 64 ff 9b` + 8 zero bytes): use the last 4 bytes.
  - `2002::/16`: use bytes 2-5.
  - `::/96`: first 12 bytes zero, and the address is neither `::` nor `::1`. Use the last 4 bytes.
  - In each case, return `ClassifyIP(net.IPv4(...))`.
- Add `64:ff9b:1::/48` and `fec0::/10` (`ip[0] == 0xfe && ip[1]&0xc0 == 0xc0`) to the private case.
- Update the doc comment.

- [ ] **Step 4: Run** `go test ./internal/fetch -count=1`. Expected: PASS.

- [ ] **Step 5: Commit**: `fix(fetch): classify CGNAT, benchmark, site-local and IPv4-carrying IPv6 ranges (C5)`.

### Task 5: Fake-IP exemption in strict mode (C5, Q31)

**Files:**
- Modify: `internal/fetch/fetch.go` (`Fetcher`, `New`, the `dialContext` call)
- Modify: `internal/fetch/ip.go` (`dialContext`)
- Test: `internal/fetch/fetch_test.go`

**Interfaces:**
- Produces: `Fetcher.fakeIP func(ctx context.Context) bool`. Unexported. `New` sets it to a probe wrapped in `sync.OnceValue`-style caching per Fetcher. Tests replace it.
- Produces: `dialContext(strict bool, resolver *net.Resolver, fakeIP func(context.Context) bool)`.

- [ ] **Step 1: Write the failing tests** `TestFakeIPExemption`. Use the existing fake-resolver pattern in `fetch_test.go`:
  - **(a)** strict, host `example.test` resolving to `198.18.0.5`, `fakeIP` returning true: the dial is not rejected by SSRF.
  - **(b)** the same, with `fakeIP` returning false: the error contains `(private)`.
  - **(c)** strict, URL `http://198.18.0.5/`: rejected with `(private)` even when `fakeIP` returns true.
  - **(d)** non-strict: `fakeIP` is never called. Assert with a counter.

  Each case asserts the SSRF error text or its absence, not a successful fetch.

- [ ] **Step 2: Run** `go test ./internal/fetch -run TestFakeIPExemption -count=1`. Expected: FAIL to compile, then FAIL.

- [ ] **Step 3: Implement.**
- Switch the dialer from `Control` to `ControlContext`, which receives `ctx`; the logic is otherwise unchanged.
- In the dial `ControlContext`, when `private && strict`, compute `in198 := ip4 != nil && ip4[0] == 198 && ip4[1]&0xfe == 18`.
- Allow the address only when `in198 && net.ParseIP(host) == nil && fakeIP(ctx)`. The `host` here is the pre-resolution one.
- The default probe (`U: sandbox/fetch.ts:40-65`):
  - resolve `hex(8 random bytes) + ".invalid"` with the Fetcher's resolver (nil means `net.DefaultResolver`) and a 1500 ms timeout;
  - the result is true only if the lookup returns at least one address and every address is in `198.18/15`;
  - compute it once per Fetcher.

- [ ] **Step 4: Run** `go test ./internal/fetch -count=1`. Expected: PASS.

- [ ] **Step 5: Commit**: `fix(fetch): allow Fake-IP proxy answers in strict mode (C5)`.

### Task 6: Fetch request headers (C6)

**Files:**
- Modify: `internal/fetch/fetch.go:128-140` (`follow`, where each hop's request is built)
- Test: `internal/fetch/fetch_test.go`

**Interfaces:**
- Consumes: `buildinfo.Version("") string`.

- [ ] **Step 1: Write the failing test** `TestFetchHeaders`. Use an `httptest` server that redirects once (302) and then returns 200. On **both** hops, `User-Agent` starts with `cmgo/` and does not contain `http`, and `Accept == "*/*"`.

- [ ] **Step 2: Run** `go test ./internal/fetch -run TestFetchHeaders -count=1`. Expected: FAIL.

- [ ] **Step 3: Implement.** On each request in `follow`, set `User-Agent: "cmgo/" + buildinfo.Version("")` and `Accept: "*/*"`. Compute the version once in `New`. Error text is unchanged.

- [ ] **Step 4: Run** `go test ./internal/fetch ./internal/mcpserver -count=1`. Expected: PASS.

- [ ] **Step 5: Commit**: `fix(fetch): send a cmgo User-Agent and Accept header (C6)`.

### Task 7: WebFetch to claude.ai hosts is never redirected (H17)

**Files:**
- Modify: `internal/routing/route.go:63-70`
- Test: `internal/routing/route_test.go`

**Interfaces:**
- Produces: `neverDenyHost(rawURL string) bool`. It is true when the URL parses and its lowercased hostname equals, or ends in `.` + one of, `claude.ai`, `claude.site`, `claudeusercontent.com`.

- [ ] **Step 1: Write the failing test** `TestWebFetchNeverDenyHosts`. With the MCP server ready and the caller not a subagent, use the existing `TestRouteGrepAndWebFetch` setup.
- `https://claude.ai/public/artifacts/x`, `https://a.claudeusercontent.com/y` and `https://CLAUDE.SITE/` give `Decision{}`.
- `https://evilclaude.ai/`, `https://claude.ai.evil.com/` and `https://example.com/` still give `Action == "deny"`.

- [ ] **Step 2: Run** `go test ./internal/routing -run TestWebFetchNeverDenyHosts -count=1`. Expected: FAIL.

- [ ] **Step 3: Implement.** In the `WebFetch` case, check `neverDenyHost(url)` after `canRedirect` and before the deny. Cite `U: contracts/constants.ts:351-352`.

- [ ] **Step 4: Run** `go test ./internal/routing ./internal/hookcmd -count=1`. Expected: PASS. The golden tests are unchanged.

- [ ] **Step 5: Commit**: `fix(routing): never redirect WebFetch to claude.ai artifact hosts (H17)`.

### Task 8: Remove the repro tests, full verification, PR

**Files:**
- Delete: `internal/security/gap_repro_test.go`, `internal/security/gap_control_repro_test.go`, `internal/fetch/gap_repro_test.go`

- [ ] **Step 1:** Run `go test -tags repro ./internal/security ./internal/fetch -run Repro -count=1`. Expected: every case still failing is a C5 IP that the spec classifies as **private**, not blocked (`100.100.100.200`, `198.18.0.1`, `fec0::1`, `64:ff9b:1::1`). Anything else failing is a bug: stop and report.
- [ ] **Step 2:** Delete the three repro files. Run `go build ./... && gofmt -l . && go vet ./...`. Expected: no output, exit 0.
- [ ] **Step 3:** Run `go test ./... -count=1`. Expected: all packages `ok`. Then run `go test -race ./... -count=1 2>&1 | tail -5`. Expected: `ok` lines and no `DATA RACE`.
- [ ] **Step 4:** Run `go list -deps ./cmd/cmgo-hook | grep -E 'internal/(mcpserver|executor|fetch)$'`. Expected: no output.
- [ ] **Step 5:** Wait until `sysctl -n vm.loadavg` shows a 1-minute load under 5. Then run `go build -o bin/ ./cmd/cmgo ./cmd/cmgo-hook && python3 -I bench/hook-latency.py bin/cmgo-hook`. Expected: p95 <= 10 ms. If it fails under load, report the load average with the numbers.
- [ ] **Step 6:** Commit: `test: drop repro tests replaced by spec tests`. Report to the reviewer session ("context"). Do not push; the reviewer opens the PR.

The PR body carries:
- the outputs of Steps 2-5;
- the list C2, C2b, C3, C4, C5, C6, C7, C8, H17;
- the dropped items C1, C9, C16 and H10, with the reasons from spec §1;
- the Review Focus item 1 behavior change: single-slash Read rules are now base-relative, so absolute rules need `//`. The owner's only Read rule already uses `//`.
