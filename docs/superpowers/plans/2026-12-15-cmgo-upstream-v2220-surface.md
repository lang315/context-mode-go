# cmgo PR 7a: upstream v2.2.20 surface fixes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Port three upstream v2.2.20 fixes: Claude Code's short scratchpad path is a root, a handle `source` acts on one source in `ctx_search` and `ctx_purge`, and an https to http redirect is refused.

**Architecture:** All server-side. `scratchpadDir` gains a second layout. `store.SearchOpts`, `Store.Timeline` and `Store.PurgeSource` gain a source id filter used only when the pick came from a handle. `fetch.(*Fetcher).follow` gains one redirect check.

**Tech Stack:** Go 1.27, ncruces go-sqlite3.

**Spec:** `docs/superpowers/specs/2026-12-15-cmgo-upstream-v2220-surface-design.md` (read all of it). Facts: `docs/superpowers/research/2026-12-15-upstream-v2.2.20/facts-7a.md`.

The owner approved this plan on 2026-12-15 (Q188).

## Global Constraints

- Branch `upstream-v2220-surface` (base: `upstream-v2-ranking` at `12e85b6`, plus the reviewer's docs commits). Do not push.
- No migration, no hook change, no `install` change, no golden change, no reply text change except the one new fetch error (spec §3).
- Short scratchpad id: `sha256(strings.ToLower(sid))`, `binary.BigEndian.Uint64(sum[:8]) % 1_000_000_000_000`, `fmt.Sprintf("%012d", n)`.
- Handle filter applies only when `pick.Via == "handle" && pick.ID != 0`.
- New fetch error text, exact: `redirect from https to http refused (downgrade)`.
- cmgo is installed live: run binaries only with `CMGO_DIR`, `HOME` and `CLAUDE_CONFIG_DIR` in scratch. No `go install`, `cmgo install`, npm, node or `claude`. Never touch `~/.claude`.
- `upstream/context-mode`: git and read tools only.
- Commits in English, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Import grouping: stdlib, blank line, module imports. Do not edit CLAUDE.md, the spec or this plan.

## Review Focus

1. A session with both a long and a short scratchpad: the long one wins (upstream order). Test: `TestScratchpadDirShort` row "both" (Task 1).
2. A short scratchpad dir that is a symlink, or `s` itself a symlink, to a dir the user owns: refused. Test: `TestScratchpadDirShort` rows "link" (Task 1).
3. A handle whose text is also a stored label: the label wins and the purge or search still covers every source with that label. Test: `TestPurgeSourceHandleVsLabel` (Task 2).
4. A handle naming a source in another worktree, default scope `worktree`: zero hits, never the current worktree's same-label source; the `is stored in scope "project"` hint only when the current worktree has no source with that label. Test: `TestSearchHandleOtherWorktree` (Task 2).
5. An https to `file:` redirect keeps the old message (the scheme check runs first). Test: `TestFollowRedirectDowngrade` row "https to file" (Task 3).

---

### Task 1: Short scratchpad (spec §1)

**Files:**
- Modify: `internal/mcpserver/roots.go` (`scratchpadDir`, its doc comment, the `(spec §4 root 4)` comment in `localRoots`)
- Test: `internal/mcpserver/roots_test.go`

**Interfaces:**
- Produces: `func shortScratchpadID(sessionID string) string` (unexported, in `roots.go`).

- [ ] **Step 1: Write the failing tests.**
  - `TestShortScratchpadID`: table `sess-1491-a` gives `682865243779`; `sess-1491-b` gives `818571057489`; `sess-1491-c` gives `008529332270`; `cff559b8-5989-4128-92c0-af594c0b533c` gives `612706831300`; `SESS-1491-A` gives `682865243779` (lowercased).
  - `TestScratchpadDirShort`, all under `base := <tmp>/claude-<uid>` built with `mkdirs`. Rows:
    - "short": only `s/682865243779/scratchpad` exists; sid `sess-1491-a` returns that path.
    - "both": `slug/sess-1491-a/scratchpad` and `s/682865243779/scratchpad` exist; the long one is returned.
    - "other session": only `s/818571057489/scratchpad` exists; sid `sess-1491-a` returns `""`.
    - "link pad": `s/682865243779/scratchpad` is a symlink to an owned dir; `""`.
    - "link id": `s/682865243779` is a symlink; `""`.
    - "link s": `s` is a symlink to an owned dir holding `682865243779/scratchpad`; `""`.
    - "other owner": with `uid+1`, `""` (refused at the `base` check already; kept as a guard).
  - `TestScratchpadCacheRechecked` gets a short-layout twin: `TestScratchpadCacheRecheckedShort`. Find the short pad once, swap it for a link, and the next `localRoots()` no longer lists it.
- [ ] **Step 2: Run** `go test ./internal/mcpserver -run 'TestShortScratchpadID|TestScratchpadDir|TestScratchpadCacheRechecked' -count=1`. Expected: FAIL (`undefined: shortScratchpadID`, then "short" rows).
- [ ] **Step 3: Implement.**
  - `shortScratchpadID` uses `crypto/sha256` and `encoding/binary`.
  - In `scratchpadDir`, after the loop, check `s`, `s/<id>`, `s/<id>/scratchpad` with `ownedDir` and return the pad, else `""`.
  - The doc comment names both layouts and cites `U:src/entries/server.ts:182-211` and spec 7a §1.
- [ ] **Step 4: Run** `go test ./internal/mcpserver -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(roots): Claude Code short scratchpad path (upstream #1491)`.

### Task 2: A handle names one source (spec §2)

**Files:**
- Modify: `internal/store/search.go` (`SearchOpts.SourceID`, `scopeSQL`), `internal/store/timeline.go` (`Timeline` and its doc comment), `internal/store/purge.go` (`PurgeSource` and its doc comment at :68-71), `internal/mcpserver/purge.go` (doc comment at :76), `internal/mcpserver/search.go` (`(*searcher).search`, the `Timeline` call), `internal/store/replay_test.go` (set `o.SourceID`), `internal/store/timeline_test.go` (callers get the new argument)
- Test: `internal/store/sources_test.go`, `internal/store/timeline_test.go`, `internal/mcpserver/search_test.go`, `internal/mcpserver/purge_test.go`

**Interfaces:**
- Produces:
  - `store.SearchOpts.SourceID int64` (0 = none);
  - `func (s *Store) Timeline(k Key, scope, source string, sourceID int64, afterMs int64, limit int, mem []TimelineRow) ([]TimelineRow, bool, error)`;
  - a helper on the searcher, `func (s *searcher) handleID() int64`, returning `s.pick.ID` when `s.pick != nil && s.pick.Via == "handle" && s.pick.ID != 0`, else 0.

Fixture for every test below: one project `/p`, two worktrees `/p` and `/p/wt2` (`Key{Project: "/p", Worktree: ...}`). Index label `snap` with content `SNAPSHOT phase=OLD` in `/p` (id A), and `SNAPSHOT phase=NEW` in `/p/wt2` (id B).

- [ ] **Step 1: Write the failing tests.**
  - `store`:
    - `TestSearchSourceID`: `SearchWithFallback("SNAPSHOT", SearchOpts{Project:"/p", Scope:"project", Source:"snap", SourceExact:true, SourceID:A})` returns only source A; with `SourceID: 0` it returns both.
    - `TestTimelineSourceID`: `Timeline(tk("/p"), "project", "snap", A, 0, 10, nil)` lists only A's row; with 0 it lists both.
    - `TestPurgeSourceHandle`: `PurgeSource("/p", SourceHandle(A))` returns 2 (1 chunk + 1 row). Then B still exists (`ResolveSource(..., "project", "snap", false)` gives ID B). `PurgeSource("/p", "snap")` on a fresh pair returns 4.
    - `TestPurgeSourceHandleVsLabel` (a guard: it passes before the change too, since the label wins): also index a label equal to `SourceHandle(A)` (content `x`) in `/p`. `PurgeSource("/p", SourceHandle(A))` deletes that label's source only (`Via` is `"label"`), and A and B remain.
    - Keep `TestPurgeSource` and the `storage_test.go` purge tests passing unchanged.
  - `mcpserver`: index A with the harness's `h.index` helper (current worktree); index B with `h.Deps.Store.Index(k2, "snap", ...)` where `k2 := h.Deps.key()` with `Worktree` changed to another dir (the project key is the lowercased temp path, not `/p`):
    - `TestSearchHandleProject`: `ctx_search {"queries":["SNAPSHOT"],"source":"<handle A>","scope":"project"}` contains `phase=OLD` and not `phase=NEW`; with handle B, the reverse; with `"source":"snap"`, both.
    - `TestSearchHandleOtherWorktree`, two rows, default scope:
      - `"source":"<handle B>"` replies exactly `No hits in scope "worktree" across 1 source(s).` (the count is by label and A shares it), with no `phase=OLD`;
      - also index C with label `only-b` in the other worktree only; `"source":"<handle C>"` replies with no hit and contains `is stored in scope "project"` (built at `internal/mcpserver/search.go:372-373`).
    - `TestSearchHandleTimeline`: `ctx_search {"queries":[],"source":"<handle A>","sort":"timeline","scope":"project"}` lists `phase=OLD` and not `phase=NEW`.
    - `TestPurgeHandleKeepsOther`: `ctx_purge {"source":"<handle A>","confirm":true}` replies `ctx_purge: deleted 2 rows (scope: source). This cannot be undone.`; then a project search for `SNAPSHOT` still shows `phase=NEW`.
- [ ] **Step 2: Run** `go test ./internal/store ./internal/mcpserver -run 'SourceID|Handle' -count=1`. Expected: FAIL (compile errors first, then the wrong results).
- [ ] **Step 3: Implement.**
  - `scopeSQL`: `AND sources.id = ?` when `SourceID != 0`, appended after the label clause.
  - `Timeline`: in the sources branch, `AND id = ?` when `sourceID != 0`.
  - `PurgeSource`: when `p.Via == "handle" && p.ID != 0`, delete by `project = ? AND id = ?`; else as now.
  - `(*searcher).search` sets `o.SourceID = s.handleID()`, and the timeline call passes `s.handleID()`.
  - `replay_test.go` sets `o.SourceID` the same way.
  - Leave `CountSources`, the ordered read, the card and `batch.go` as they are (spec §2).
- [ ] **Step 4: Run** `go test ./internal/store ./internal/mcpserver -count=1`. Expected: PASS, goldens included.
- [ ] **Step 5: Commit** `feat(search): a handle source acts on one source in ctx_search and ctx_purge (upstream #1489, #1493)`.

### Task 3: Refuse an https to http redirect (spec §3)

**Files:**
- Modify: `internal/fetch/fetch.go` (`follow`)
- Test: `internal/fetch/fetch_test.go`, `internal/mcpserver/fetchindex_test.go`

- [ ] **Step 1: Write the failing tests.**
  - `TestFollowRedirectDowngrade` in `fetch` (package-internal). Use a fake `http.RoundTripper` that records each request URL and answers per URL (every response needs a non-nil `Body`, e.g. `io.NopCloser(strings.NewReader(""))`; `follow` closes it on a 3xx): a 302 with the row's `Location`, or a 200 with body `page`. Call `f.follow(ctx, rt, u)` with `f := New(false)` and `u, _ := url.Parse(start)`. Rows:
    - "https to http": start `https://a.test/x`, Location `http://a.test/y`. Error text exactly `redirect from https to http refused (downgrade)`; only `https://a.test/x` was requested.
    - "https to https": Location `https://a.test/y`. A 200 response; both URLs were requested.
    - "http to https": start `http://a.test/x`, Location `https://a.test/y`. Followed.
    - "relative on https": Location `/y`, which stays https. Followed.
    - "https to file": Location `file:///etc/passwd`. Error `SSRF blocked: redirect to non-http(s) scheme file:`.
  - Wording pin (passes before the change too): in `fetchindex_test.go`, check the reply wording through `fetchErrorText`: `fetchErrorText("https://a.test/x", errors.New("redirect from https to http refused (downgrade)"))` gives `Failed to fetch https://a.test/x: redirect from https to http refused (downgrade)`. If `fetchErrorText` already has such a table test, add this as a row; no new server is needed.
- [ ] **Step 2: Run** `go test ./internal/fetch -run TestFollowRedirectDowngrade -count=1`. Expected: FAIL on the "https to http" row (the redirect is followed).
- [ ] **Step 3: Implement.** In `follow`, after the scheme check: `if u.Scheme == "https" && next.Scheme == "http" { return nil, hop, errors.New("redirect from https to http refused (downgrade)") }`. Add a one-line comment citing `U:src/core/sandbox/fetch.ts:318-319` and spec 7a §3.
- [ ] **Step 4: Run** `go test ./internal/fetch ./internal/mcpserver -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(fetch): refuse a redirect from https to http (upstream #1462)`.

**Checkpoint** (all tasks): send the reviewer the following:
- gofmt output, `go vet ./...`, `go test ./... -count=1`, and the `-race` tail for `./internal/mcpserver ./internal/store ./internal/fetch`;
- the commit list;
- the proposed CLAUDE.md text (spec §4).

No bench: no hot path changes (one extra `AND` in a WHERE, one string compare per redirect, and three lstat calls only when the long scratchpad is missing).
