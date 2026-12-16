# cmgo PR 7a: upstream v2.2.20 surface fixes (design)

Date: 2026-12-15. Branch `upstream-v2220-surface`, stacked on `upstream-v2-ranking` (PR #28). Owner decisions Q171-Q187 (2026-12-15). Research: `docs/superpowers/research/2026-12-15-upstream-v2.2.20/` (`delta.md`, `facts-7a.md`). Upstream reference: `upstream/context-mode` at tag `v2.2.20`.

Three upstream changes that touch the surface cmgo copies, all server-side (installed by `go install`; no `cmgo install`, no migration, no hook change):

| Item | Upstream | What |
|---|---|---|
| T3 | 47e1a623 (#1491, v2.2.17) | Claude Code's short scratchpad path is an allowed root |
| T1+T2 | 1748dcba (#1489, v2.2.15), a3e28011 (#1493, v2.2.17) | a handle `source` acts on that one source in `ctx_search` and `ctx_purge` |
| T4 | 6383249b (#1462, v2.2.8) | a redirect from https to http is refused |

Not in this PR: T5 `permissions.ask` (PR 7b), and the items the owner chose to skip (Q178, Q179: Code Mode script ids, code-text deny, doctor D10, new pointer wording). The open PRs #21-#28 are not changed (Q172).

## 1. T3: short scratchpad (Q174, Q184)

- Claude Code 2.1.337 and later may put a session's scratchpad at `<tmp>/claude-<uid>/s/<id>/scratchpad` instead of `<tmp>/claude-<uid>/<slug>/<session id>/scratchpad`. On this machine 114 such dirs exist on 2026-12-15, and 95 of them match a session id by the formula below (`facts-7a.md` "Machine check").
- `<id>` (U:src/entries/server.ts:209-211): SHA-256 of `strings.ToLower(session id)` (UTF-8), the first 8 bytes as a big-endian uint64, `% 1_000_000_000_000`, printed as 12 decimal digits with leading zeros (`%012d`).
  - Test vectors (all checked against upstream's literals or this machine): `sess-1491-a` gives `682865243779`; `sess-1491-b` gives `818571057489`; `sess-1491-c` gives `008529332270`; `cff559b8-5989-4128-92c0-af594c0b533c` gives `612706831300`.
- `scratchpadDir(base, uid, sessionID)` (`internal/mcpserver/roots.go`) keeps its long-form loop first. Only when it finds nothing, it tries `<base>/s/<id>/scratchpad`. Each of `s`, `s/<id>` and `s/<id>/scratchpad` must pass `ownedDir` (lstat, a real dir, not a link, owned by uid), as `base` does already. The long form keeps the original session id; only the short form lowercases it.
- The session id source is unchanged (Q184): `Deps.session()`. cmgo does not read `_meta["claudecode/sessionId"]` or `CLAUDE_CODE_SESSION_ID`.
- The kept-dir re-check in `(*Deps).scratchpad()` (four `ownedDir` calls from the dir up three levels) works for both layouts unchanged: `base/s/<id>/scratchpad` has the same depth as `base/<slug>/<sid>/scratchpad`. cmgo keeps this re-check; upstream does not re-check a cached hit.
- No reply text changes: a path in the short scratchpad is now allowed where it got the OUTSIDE_ROOT line.

## 2. T1+T2: a handle names one source (Q175, Q185, Q186)

Upstream rule (U:src/core/tools/search.ts:118-120 `handleIds`, purge.ts:52-62): when the given `source` resolved through a handle (`via: "handle"`, which happens only when no stored label equals the given text) and the row exists, every label filter also requires that source id. A label, a suffix pick, a label that is also another source's handle (`via: "label"` with `Other`), and an unknown text behave as before.

In cmgo that is `p.Via == "handle" && p.ID != 0` on the `store.Pick` that `ResolveSource` returns.

- Ranked search (`(*searcher).search`, `internal/mcpserver/search.go`): set a new `store.SearchOpts.SourceID int64` (0 = no id filter) from the pick. `scopeSQL` (`internal/store/search.go`) adds `AND sources.id = ?` when `SourceID != 0`. The porter list, the trigram list and the typo-correction retry all use that WHERE, so all three are covered.
- Timeline (`sort: "timeline"`): `Store.Timeline` takes a `sourceID int64` after `source`. When non-zero, the sources branch adds `AND id = ?`. The events branch is unchanged.
- `ctx_purge` (`Store.PurgeSource`): with a handle pick, delete that one source row and its chunks (`deleteSourceChunks(tx, "project = ? AND id = ?", ...)`, `DELETE FROM sources WHERE project = ? AND id = ?`). Otherwise it deletes by label, as now. The reply is unchanged: `ctx_purge: deleted N rows (scope: source). This cannot be undone.`, with N = chunks + source rows.
- Unchanged, as upstream:
  - the zero-hit source counts (`CountSources` stays by label);
  - the ordered read (`queries:[""]`) and the source card (`queries:[]`), which already read by `pick.ID`;
  - `ctx_batch`'s own-source search by label.
- Scope (Q185): a handle of a source outside the asked scope (another worktree, or another session with `scope: "session"`) resolves project-wide with `InScope == false`. With the id filter the search then finds no hit. The zero-hit counts stay by label (U:search.ts:66-76), so when the current worktree has a source with that label the reply is only `No hits in scope "worktree" across 1 source(s).`, and when it has none the existing `is stored in scope "project"` hint follows. Before this change the label filter could return the current worktree's same-label source. This is upstream parity.
- Paging (code review note, parity): for a label longer than `echoMaxBytes`, `s.arg` becomes the newest row's handle, so the `More:` paging lines, and the zero-hits hint, pass that handle. A project-scope search by such a label held in two worktrees then pages through one source from page 2 on. Upstream `named()` (U:search.ts:122-124) does the same; kept.
- cmgo has no JSON-rows reply and no position listing (H9), the other two paths a3e28011 changed, so nothing is ported there.
- Where it shows in cmgo: `Store.Index` replaces a source of the same (project, worktree, label), so two sources share a label only across worktrees (or old `worktree = ''` rows). The fix is visible with `scope: "project"`, the project timeline, and `ctx_purge`, which works project-wide. In the live DB on 2026-12-15 no two sources share a label, so nothing was lost so far.
- Tests (Q186): unit tests only, in `store` and `mcpserver`, with two worktrees of one project. No new golden case: a golden case is one call on one worktree, so it cannot check that the other source survives. No `npm install` of a v2.2.20 copy is needed (Q183 falls away).
- `internal/store/replay_test.go` resolves a handle to `o.Source`. Set `o.SourceID` there the same way so it keeps matching the product.

## 3. T4: no https to http redirect (Q176, Q187)

- `(*Fetcher).follow` (`internal/fetch/fetch.go`) keeps its order: hop cap, parse `Location`, non-http(s) scheme check. After those it adds: when the current URL is `https` and the next is `http`, return `errors.New("redirect from https to http refused (downgrade)")`. No request is made for the refused hop.
  - The new check comes after the scheme check (Q187). An https to `file:` or `ftp:` redirect keeps today's `SSRF blocked: redirect to non-http(s) scheme <s>:`. Upstream checks the downgrade first, so it gives `ERR_REDIRECT_DOWNGRADE` there; either way the fetch is refused.
- Reply through `ctx_index` `url` (`fetchErrorText`): `Failed to fetch <url>: redirect from https to http refused (downgrade)`. This is cmgo's fetch error style, the TS-fork form, not v2's `Fetch failed: <code>. ...` (that text was never copied).
- http to https and https to https are followed, as now.
- Test: drive `follow` with a fake `http.RoundTripper` that answers a 302 for an https URL. `Fetch` builds its own transport and cannot reach a TLS test server.
- No golden change: no golden case fetches a URL that fails.

## 4. Docs to update (the reviewer edits CLAUDE.md)

- CLAUDE.md:
  - the MCP tools paragraph: the session scratchpad covers both layouts;
  - `ctx_search` and `ctx_purge` with a handle act on one source;
  - the first paragraph: the v2 surface follows v2.2.7 plus the v2.2.20 fixes of this spec.
- `docs/superpowers/specs/2026-12-05-cmgo-upstream-index-design.md` §4 root 4 points to §1 of this spec. That spec is not edited; the code comment cites both.
