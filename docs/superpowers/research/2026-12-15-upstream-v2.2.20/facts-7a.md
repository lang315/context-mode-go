# Facts for spec 7a: T3, T1+T2, T4 (upstream v2.2.7 -> v2.2.20)

Sources: `git -C upstream/context-mode show v2.2.20:<path>` (called `U:`), commits named below, cmgo working tree on branch `upstream-v2220-surface`. Nothing was run except git, grep, sed, ls, stat and one `python3 -I` hashlib script. Line numbers are v2.2.20 for `U:` and the working tree for cmgo.

---

## T3 Claude Code short scratchpad (47e1a623, #1491)

### A. Upstream v2.2.20

Fix commit 47e1a623 touches `src/entries/server.ts` (+21 -2) and `docs/architecture/DEVIATIONS.md` (row `D-1491-CC-SHORT-SCRATCHPAD-1`). The tests came in the red commit c851ea9a, `tests/0007-mcp-server.test.mjs` (the fix commit has none).

`U:src/entries/server.ts`:

```ts
173 const CC_TMP_ENV = "CLAUDE_CODE_TMPDIR";
174 const CC_TMP_DEFAULT = "/tmp";
175 const CC_USER_DIR_PREFIX = "claude-";
176 const CC_SCRATCHPAD_DIR = "scratchpad";
177 const CC_SHORT_DIR = "s";
178 const CC_SHORT_ID_MOD = 10n ** 12n;
179 const CC_SHORT_ID_DIGITS = 12;
182 function scratchpadOf(meta, env): string | undefined {
183   const uid = process.getuid?.();
184   const envKey = HOST_SESSION_ENV[CC_AGENT];             // "CLAUDE_CODE_SESSION_ID" (contracts/constants.ts:238)
185   const sid = metaString(meta, "claudecode/sessionId") ?? (envKey === undefined ? undefined : env[envKey]);
186   if (uid === undefined || sid === undefined || sid === "" || sid === "." || sid === ".." || sid.includes("/")) return undefined;
187   const userDir = join(env[CC_TMP_ENV] || CC_TMP_DEFAULT, CC_USER_DIR_PREFIX + uid);
188   const key = userDir + "\0" + sid;
189   const hit = scratchpads.get(key);  if (hit !== undefined) return hit;   // cache hit is not re-checked
191   if (!ownDir(userDir, uid)) return undefined;
192   for (const slug of readdirSync(userDir)) {                // 1) long form first
193     const sessionDir = join(userDir, slug, sid);
194     const dir = join(sessionDir, CC_SCRATCHPAD_DIR);
195     if (!ownDir(dir, uid) || !ownDir(sessionDir, uid) || !ownDir(join(userDir, slug), uid)) continue;
196     scratchpads.set(key, dir);  return dir;
198   }
199   const shortDir = join(userDir, CC_SHORT_DIR);             // 2) short form
200   const idDir = join(shortDir, shortScratchpadId(sid));
201   const dir = join(idDir, CC_SCRATCHPAD_DIR);
202   if (!ownDir(dir, uid) || !ownDir(idDir, uid) || !ownDir(shortDir, uid)) return undefined;
203   scratchpads.set(key, dir);  return dir;
209 function shortScratchpadId(sid: string): string {
210   const n = createHash("sha256").update(sid.toLowerCase()).digest().readBigUInt64BE() % CC_SHORT_ID_MOD;
211   return String(n).padStart(CC_SHORT_ID_DIGITS, "0");
215 function ownDir(p, uid) { const st = lstatSync(p); return st.isDirectory() && st.uid === uid; }  // catch -> false
```

Exact algorithm:

- Hash input: the session id string, `toLowerCase()`, UTF-8 (Node default of `update(string)`), SHA-256.
- Take the first 8 bytes of the 32-byte digest as an unsigned 64-bit big-endian integer, then `% 10^12`, then decimal, left-padded with `0` to 12 digits. No hex step.
- The long form uses the session id as is (not lowercased). Only the short form lowercases.
- Order of tries: (1) `<userDir>/<each entry>/<sid>/scratchpad` for every entry of `readdirSync(userDir)`, first hit wins (this includes an entry named `s`, harmless). (2) only if none: `<userDir>/s/<12 digits>/scratchpad`. The host keeps the long folder when it exists (comment at 165-168), which is why the long form goes first.
- Checks (`ownDir` = `lstat`, a real directory, `st.uid === uid`; a link, missing path or another owner is false): long form `userDir`, `<slug>`, `<slug>/<sid>`, `.../scratchpad`. Short form `userDir`, `s`, `s/<id>`, `.../scratchpad`. All four per form. No scan of `s/`, no pattern.
- `<tmp>` is `env.CLAUDE_CODE_TMPDIR` if set and non-empty, else the literal `/tmp`. Not `os.tmpdir()`, not `TMPDIR`, no `realpath`. `/tmp` on macOS is a link to `/private/tmp`; that works because `lstat` only judges the last component (`/tmp/claude-501`). `uid` is `process.getuid()`.
- Session id in the server: `_meta["claudecode/sessionId"]` of the tools/call (non-empty string, `metaString` at server.ts:80), else env `CLAUDE_CODE_SESSION_ID`. Reached only when a tool reads `ctx.hostRoots` (a `path=`/`file=` call), only for agent `claude-code` (server.ts:357). A found dir is kept per process in `scratchpads` by `userDir + "\0" + sid`; a miss is not kept.
- Not changed: the hook path (SessionStart/UserPromptSubmit).

Upstream tests (c851ea9a, `tests/0007-mcp-server.test.mjs`, helper `ccShortScratch`): three tests, ids are literals "from the host function (known-good, not recomputed)":

```js
const SHORT_ID = { "sess-1491-a": "682865243779", "sess-1491-b": "818571057489", "sess-1491-c": "008529332270" };
```

1. `#1491 claude-code: ctx_execute(file=) reads a file in the session scratchpad at s/<12 digits>/scratchpad in one round` (sess-1491-a, 257-line file, asserts no error, output contains `r1491 lines 258`, `round == 1` i.e. no roots round trip).
2. `#1491 claude-code: ctx_index indexes a file in the s/<12 digits>/scratchpad of a session whose id starts with zeros` (sess-1491-c; asserts path contains `s/008529332270/scratchpad`, reply starts with `Indexed `, round 1).
3. `#1491 claude-code: another session's s/<12 digits>/scratchpad and a linked one stay outside` (sess-1491-b is the session; its own pad is replaced by a symlink to an outside dir; sess-1491-a's pad also exists; both paths must give `isError` and a one-line reply, i.e. OUTSIDE_ROOT).
   Fixture: `<slug>/<sid>/` holds `started/` and `tasks/` only (as in the report), the pad is under `s/`; env `CLAUDE_CODE_TMPDIR=<tmp>`, `CLAUDE_CODE_SESSION_ID=<sid>`.

I verified the three literals with the algorithm below: they match (table in "Worked example").

### Worked example (python3 -I, hashlib)

```python
import hashlib
d = hashlib.sha256(s.lower().encode()).digest()
n = int.from_bytes(d[:8], "big")
print(str(n % 10**12).zfill(12))
```

| session id | digest[:8] hex | uint64 BE | mod 10^12 | 12 digits |
|---|---|---|---|---|
| `cff559b8-5989-4128-92c0-af594c0b533c` | `c4285ec0cf4afbc4` | 14134651612706831300 | 612706831300 | `612706831300` |
| `sess-1491-a` | `be6a90203c744683` | 13720937682865243779 | 682865243779 | `682865243779` (= upstream literal) |
| `sess-1491-b` | `b372645a2b56c951` | 12930507818571057489 | 818571057489 | `818571057489` (= upstream literal) |
| `sess-1491-c` | `25fa9bc86280382e` | 2736671008529332270 | 8529332270 | `008529332270` (= upstream literal, zero-padded) |

So for `cff559b8-5989-4128-92c0-af594c0b533c` the short pad is `<tmp>/claude-<uid>/s/612706831300/scratchpad`. Go equivalent: `binary.BigEndian.Uint64(sum[:8]) % 1_000_000_000_000` printed with `%012d` (uint64 mod fits, no big.Int).

### Machine check

- `/private/tmp/claude-501` and `/private/tmp/claude-501/s`: both `lang drwx------` (real dirs, owner lang, uid 501).
- `ls /private/tmp/claude-501/s`: 114 names, all 12 digits (first `001505294669`, a leading-zero case exists). Each holds a `scratchpad` dir.
- Session ids = file names `~/.claude/projects/*/<uuid>.jsonl` (names only): 599. Hash each, compare to the 114 names: **95 matches** (e.g. `074c02c1-0674-44a0-9470-5252860aa261` -> `473416472363`, `4a42107a-11c0-4e7b-a705-9d9beca8a65d` -> `511939002690`, `997d4426-07e0-4af8-856d-7841dde2a771` -> `917344055516`). The formula is confirmed against real host output.
- The current session `cff559b8-...` has no `s/612706831300`: it uses the long form (`-Users-...-context-mode-go/cff559b8-.../scratchpad`, which the task environment names). Consistent with "host keeps the long folder when it exists".
- The 19 names without a match are most likely sessions whose jsonl is gone or lives in another dir; not investigated.

### B. cmgo code that changes

- `internal/mcpserver/roots.go:77-98` `scratchpadDir(base, uid, sessionID)`: only the long form (loop over `os.ReadDir(base)`, `ownedDir` on slug, sess, sp; `base` checked at :85). Comment cites `src/entries/server.ts:159-200`. Add the short form after the loop (`s`, `<id>`, `scratchpad`), same `ownedDir` checks, then return. The new hash helper needs `crypto/sha256`, `encoding/binary`, `strings.ToLower`.
- `roots.go:51-75` `(*Deps).scratchpad()`: calls `scratchpadDir(filepath.Join(d.Cfg.ClaudeTmpDir, "claude-"+strconv.Itoa(uid)), uid, sid)`. The kept-dir re-check at :58-63 does `sess := Dir(dir); slug := Dir(sess); ownedDir(Dir(slug)) && ownedDir(slug) && ownedDir(sess) && ownedDir(dir)`. For `base/s/<id>/scratchpad` this chain is base, `s`, `<id>`, `scratchpad`: the same depth, so it needs no change.
- `roots.go:24-44` `localRoots()` (callers: `roots.go:166`) appends `d.scratchpad()` as root 4. No change.
- `roots.go:27` comment "(spec §4 root 4)" and `roots.go:77` comment need the new form; spec `docs/superpowers/specs/2026-12-05-cmgo-upstream-index-design.md:127-131` ("Look under `claude-<uid>` for one `<slug>` that holds ...") is the text a new spec amends.
- Session id: `server.go:35-47` `(*Deps).session()` = `d.Session()` else `Store.CurrentSession(ccPID, ProjectKey)` (the session linked to the Claude Code pid by hooks). cmgo does not read `_meta["claudecode/sessionId"]` or `CLAUDE_CODE_SESSION_ID` (grep: `claudecode/` appears only in `internal/mcpserver/stats.go:107-113`, for `toolUseId`). Unchanged by T3 (see open question 1).
- tmp dir: `internal/config/config.go:19,63-65,74`: `ClaudeTmpDir` = `$CLAUDE_CODE_TMPDIR`, else `/tmp`. Same as upstream.
- Tests to extend (`internal/mcpserver/roots_test.go`): `TestScratchpadDir` (:69-108, calls `scratchpadDir(base, uid, sid)`, helpers `mkdirs`, 0o755, `putFile`; cases: found, other uid, bad ids `"" . .. a/b nope`, symlink at each step), `TestLocalRootsOrder` (:46-68, `Session: func() string`), `TestScratchpadCacheRechecked` (:229-257, swaps the pad for a link; same swap for a short pad would be the new case). The signature `scratchpadDir(base, uid, sid)` can stay.

### C. Reply text

No reply text changes. A path in the short pad is now allowed instead of the OUTSIDE_ROOT line; any other path still gets the existing line (`outsideRootLine` in tests).

---

## T1 + T2 handle scopes to one source (1748dcba #1489, a3e28011 #1493)

### A. Upstream v2.2.20

What `source` becomes first (`U:src/core/tools/search.ts:499-509`, handler):

```ts
const pick = given !== undefined && given !== DECISION_SOURCE ? pickSource(db, given, true, within) : null;
if (pick !== null) input = { ...input, source: pick.label };   // downstream code sees the LABEL
const nm = named(given, pick);
const indexed = pick !== null && pick.id !== null;
```

`U:src/core/store/fts.ts:717-749` `pickIn`/`pickSource` order: (1) a stored label wins -> `{label, id: newest row id of that label, via:"label"}`; (2) else `parseSourceHandle(source)` and the row exists in the asked scope -> `{label: row.label, id, via:"handle"}`; (3) with `suffix`, a label `<given>#...` -> `via:"suffix"`; (4) else `{label: source, id: null, via:"none"}`. `pickSource` tries the asked scope first, then every row (`EVERY_ROW`, scope "project"). `via:"handle"` happens only when no stored label equals the given text.

The new filter (search.ts:118-120, added by 1748dcba, comment extended by a3e28011):

```ts
function handleIds(pick: SourcePick | null): number[] | undefined {
  return pick !== null && pick.via === "handle" && pick.id !== null ? [pick.id] : undefined;
}
```

So the id filter applies only for `via === "handle"`. A label (also a label that looks like a handle, and `via:"label"` with `other` set), a suffix pick and "none" pass `undefined` and filter by label as before.

Code paths (v2.2.20), all keep the label filter and add `AND id = handle id`:

| path | upstream code | change |
|---|---|---|
| ranked `page()`, and the `ms.named` branch in `relevance()` | search.ts:163-180, 292-300 -> `ftsQuery(..., input.source, ids)`; fts.ts:377-383 `sourceIds` -> `:ids`; PORTER_MATCH fts.ts:53 `AND (:ids IS NULL OR s.id IN (SELECT value FROM json_each(:ids)))`, TRI at :85 | 1748dcba |
| H9 position listing `ftsListSource` (reached from `page()` when the query has no word in the source, and from the `listed` loop at search.ts:310-313) | fts.ts:424-460 LIST `AND (:ids IS NULL OR id IN (...))` | a3e28011 |
| JSON rows `jsonRowsReply` | search.ts:185-195 `JSON_SOURCE ... WHERE label = :source AND (:id IS NULL OR id = :id) ... ORDER BY id DESC LIMIT 1`, `id = handleIds(nm.pick)?.[0] ?? null` | a3e28011 |
| `sort:"timeline"` | search.ts:436 `ftsQueryTimeline(..., input.source, ms.rows, handleIds(nm.pick))`; fts.ts TL_SOURCES :506 and TL_MORE :523 | a3e28011 |
| ordered read `queries:[""]` | `orderedRead` search.ts:399-420 already used `pick.id` (and, for a label, the newest id of the label). Commit text: "The search.mjs twin and the ordered read already used the id." | none |
| source card (`queries:[]`) | `sourceCard(db, pick.id, ...)` search.ts:472-475, by id | none |
| `ctx_purge` | `U:src/core/tools/purge.ts:50-62` | a3e28011 |

Purge code (purge.ts:52-62):

```ts
// D-HANDLE-SCOPE-2 (#1493): a handle deletes that one source; a label deletes every source with it.
const pick = pickSource(db, input.source as string, false);
if (pick.via === "handle" && pick.id !== null) {
  return deleteChunkRows(raw, { sourceId: pick.id }) + changes(raw, "DELETE FROM sources WHERE id = ?", pick.id);
}
const label = pick.label;
return deleteChunkRows(raw, { label }) + changes(raw, "DELETE FROM sources WHERE label = ?", label);
```

`pickSource(db, source, false)` with default scope `EVERY_ROW`: the whole project DB (no worktree/session limit), no suffix form. Outcomes:

| given | search | purge |
|---|---|---|
| handle of an existing source, no label equals the text (`via:"handle"`) | only that source id, on ranked, H9 list, JSON rows, timeline | that source row + its chunks (count = chunks + 1) |
| handle that does not exist (`s99`, `via:"none"`) | `ids` undefined, label `s99` matches nothing -> `zeroHits` ("is not a stored source" error line); unchanged | `DELETE ... WHERE label='s99'` -> 0 rows, reply `ctx_purge: deleted 0 rows (scope: source)...`; unchanged |
| a label (also with many sources) | every source with the label (ranked, list, timeline); JSON rows: the newest of the label; ordered read: newest id of the label | every source with the label |
| handle text that is also a stored label (`via:"label"`, `other` set) | label wins, as before (collision line); no id filter | label wins; deletes every source with it |
| handle whose label also matches other sources | only the handle's id (this is the fix) | only that id (this is the fix; before, all with the label) |

`zeroHits` (search.ts:66-86) counts by label (`sourceCount(db, scope, ctx, source)`) and is unchanged: a handle with no hit still reports the label's source count.

Tests (red commits f0adc3f9 for 1748dcba, 62838119 for a3e28011; assertions are substring checks on `text`):

- `tests/prd8-index-search.test.mjs` (#1489): `snapshotPair` indexes `{source:"snapshot", content:"SNAPSHOT phase=OLD"}` then `...phase=NEW` (replies start `Indexed 1 source(s), 1 chunk(s) from s1. Label: snapshot` and `... from s2. Label: snapshot`; upstream appends a new row per index of one label, D-V1DIFF-REINDEX-1). Tests: `queries:["SNAPSHOT"], source:"s1"` has `phase=OLD` and no `phase=NEW` (and s2 the reverse); same with `queries:["SNAPSHOT","phase"]`; `source:"snapshot"` has both; the `search.mjs` twin with a handle (not ported to cmgo).
- (#1493) `rowsPair` (two sources `rows`, 30 JSON rows `{id,v}` each with `v:"oldval"` / `"newval"`): `queries:["v"], source:"s1"` has `oldval` and no `newval`, s2 the reverse; `queries:[], source:"s1"|"s2", sort:"timeline"` lists only its own text; `queries:["SNAPSHOT","zzzabsentword"]` and `["zzzabsentword"]` with `source:"s1"` never show `phase=NEW` (H9 listing); the label on JSON rows gives `newval` (newest) and the label timeline lists `phase=OLD` and `phase=NEW`.
- `tests/prd12-stats-purge.test.mjs` (#1493): `purge/source by handle`: after `snapshotPair`, `ctxPurge({source:"s1"})` returns exactly `PURGE_SUMMARY(2, "source")` ("one source row and its one chunk"), then label search shows only `phase=NEW` and `source:"s2"` still finds it. `purge/source by label`: pair plus a `kept` source, `ctxPurge({source:"snapshot"})` is `PURGE_SUMMARY(4, "source")`, `kept` still found.

### B. cmgo code that must change

cmgo resolves with `ResolveSource` and then always filters by `Pick.Label`. Pick has `ID` and `Via` ("label" | "handle" | "suffix" | ""), so the `via:"handle"` test is available as `p.Via == "handle" && p.ID != 0`.

`internal/store/sources.go:26-36` `ResolveSource(k, scope, given, suffix)`, `pickIn` :38-103: same order as upstream (label newest row, handle in scope, suffix, none). `:61-65` returns `Pick{ID: handleID, Label: label, Via: "handle"}`. Differences from upstream: no `storedLabel` canonical slash form (D-PATH-LABEL-1); not checked here.

Every place cmgo filters by label after resolving (complete list):

1. Ranked search: `internal/mcpserver/search.go:154-159` `(*searcher).search`: `o.Source, o.SourceExact = s.pick.Label, true`; `internal/store/search.go:12-19` `SearchOpts` (no id field), `:61-74` `scopeSQL` appends `AND sources.label = ?`; `internal/store/ranking.go:70-77` builds `where` once and uses it for both the porter list (`porterMatchSQL+where`, :84-87) and the trigram list (`trigramSQL` `%s`, :104), so one added `AND sources.id = ?` in `scopeSQL` reaches both. The typo-correction retry (the `len(pList) == 0` block of `ranking.go`) reuses `porter()`, so it is covered. The raw-label exclusion at :73-76 is `raw=1` when `o.Source != ""`.
2. Timeline: `search.go:476` `s.d.Store.Timeline(s.k, s.scope, s.label(), s.after, searchPageSize, s.mem)`; `internal/store/timeline.go:35` signature, `:57-60` `q += " AND label = ?"`. Events branch (`source == ""` or `session-events`) is untouched.
3. Zero-hit counts: `search.go:347` and `:362` `CountSources(s.k, scope, s.label())` (store/sources.go:97-110, `label = ?`). Upstream keeps the label here (see above), so cmgo should keep it.
4. Purge: `internal/store/purge.go:68-90` `PurgeSource(project, given)`: `ResolveSource(Key{Project: project}, "project", given, false)`, then `deleteSourceChunks(tx, "project = ? AND label = ?", project, p.Label)` and `DELETE FROM sources WHERE project = ? AND label = ?`. Caller `internal/mcpserver/purge.go:76-83` (`PurgeSource(d.Cfg.ProjectKey, source)`). Count = chunks + sources rows (`purge.go:80-90`); `deleteSourceChunks` takes a free where, so `"project = ? AND id = ?"` works.
5. Not label-based (already by id): ordered read `search.go:420-455` uses `s.pick.ID` (`SourceText`), card `search.go:400-410` `SourceCard(s.pick.ID)`. Same as upstream.
6. Not handle related: `internal/mcpserver/batch.go:207` (`mine.Source, mine.SourceExact = label, true`, the batch's own source by label); `internal/store/search.go:68-70` non-exact LIKE branch (unused by search after resolve).
7. Test helper: `internal/store/replay_test.go:123-129` resolves the handle with `ResolveSource` and sets `o.Source = p.Label`; it would diverge from the product once `SearchOpts` gets an id (optional to update).

cmgo has no JSON-rows path and no position listing (H9, `ftsListSource`): `search.go:172` comment "relevance is U:search.ts:304-374 without memory hits and the position listing"; `grep -i "jsonRows\|H9\|ListSource"` in `internal` finds none. So of the 4 paths named in a3e28011, cmgo has timeline and purge; the JSON rows and H9 changes have no cmgo target (and the ordered read already used the id).

Key structural fact: cmgo `Store.Index` replaces the source with the same `(project, worktree, label)` (`internal/store/index.go:16-25` `replaceSource`, :69-74). Upstream appends (D-V1DIFF-REINDEX-1) so there `s1`/`s2` share a label in one worktree. In cmgo two rows share a label only across worktrees of one project (key `UNIQUE(project, worktree, label)`, surface spec §3.3, docs/superpowers/specs/2026-12-04-cmgo-upstream-surface-design.md:172) or old `worktree=''` rows. So: the default search scope `worktree` already hides the other worktree's row (a handle of the other worktree's row resolves through the project fallback with `InScope=false`, then the label filter finds the current worktree's same-label row; with the id filter it finds nothing: zero hits, see open question 3). The visible bug is `scope:"project"` search, project timeline, and `ctx_purge` (project-wide by design, surface spec §3.2 line 164: "deletes every source with the resolved label"; `internal/store/sources_test.go:203-216` `TestPurgeSource` and `storage_test.go:173,260` pin the label behavior and must keep passing for labels).

### C. Reply text

No reply string changes in v2.2.7 -> v2.2.20 for these paths. The purge reply stays `ctx_purge: deleted N rows (scope: source). This cannot be undone.` (`U:contracts/constants.ts:566-568` `PURGE_SUMMARY`, cmgo `internal/mcpserver/purge.go` last line); only `N` differs: a handle gives (chunks of that source) + 1. `Source "<label>" in order, bytes ...` lines (ordered read) name the label (`isLongLabel ? shownLabel : JSON.stringify(pick.label)`, search.ts:408) and are unchanged. Collision line (`fts.ts:755-760`), card, zero-hit lines: unchanged. Upstream `ctx_purge` has no `confirm`; cmgo requires `confirm: true` (cmgo surface spec §2.5, a deliberate difference).

### Golden generator (for a "two sources, same label, by handle" case)

`tools/golden-gen/gen-v2.mjs` (610 lines) has case sets chosen by argv: `node gen-v2.mjs <scratch v2 copy> <out.json> [tools|search|index|state|units|ranking]`. ctx_search and ctx_purge cases are in the **search** set (`testdata/golden/v2-search.json`, 19 cases, `"upstream": "v2.2.7"`), not in `v2-tools.json` (24 cases: ctx_execute and ctx_batch only).

- Case definition (`gen-v2.mjs:224-243`, `searchCases`): tuples `[id, tool, input, setup?]`, e.g.
  `["q-collision", "ctx_search", { queries: [""], source: "s2" }, [{ source: "s2", content: "one\n" }, { source: "docs", content: "two\n" }]]`,
  `["p-many", "ctx_purge", { session: "a", source: "b" }]`. `tool` may also be `"hook"`. `input` may be a function of earlier results (`q-ordered-2`).
- Setup: `storeSetup(id, setup, ctxFor)` (`gen-v2.mjs:317-322`) calls `tool("ctx_index").handler({content, source}, ctxFor(e.session ?? "gen"))` per entry on a fresh DB per case (`fresh()` :306-316, project key `1111111111111111`, session default `gen`). Default setup is `docs = [{source:"docs", content:"alpha beta\n"}]`. v2.2.x upstream appends a row per index of one label, so `[{source:"snapshot", content:"SNAPSHOT phase=OLD"}, {source:"snapshot", content:"SNAPSHOT phase=NEW"}]` gives s1 and s2 with one label.
- Result entry written (`gen-v2.mjs:571-576,609`): `{id, tool, input, text, isError}` plus `setup` when given; file `{"upstream":"v2.2.7","cases":[...]}`. `text` has `<PROJ>` substituted for the scratch project. There is no multi-call case (one tool call per case), so "purge s1, then search shows s2 still stored" cannot be one golden case; a purge golden only pins the reply text with N (`deleted 2 rows` for a pair setup). The generator needs a scratch copy of **v2.2.20** (a v2.2.7 copy lacks the behavior; delta.md:139). The header literal `upstream: "v2.2.7"` at :157 and :609 would need to name v2.2.20 for new cases, but a mixed file is also possible; spec decision.
- Go reader: `internal/mcpserver/golden_v2_search_test.go` `TestGoldenV2Search`. It requires `g.Upstream == "v2.2.7" && len(g.Cases) == 19` (:50-52), inserts the setup with `h.Deps.Store.Index(k, e.Source, store.ChunkSpans(strings.TrimSuffix(e.Content, "\n"), 4096))` (:77-84) for session `"gen"`, calls `h.call(c.Tool, string(c.Input))`, replaces `h.Project` with `<PROJ>`, and compares. **Two setup entries with one label in the same worktree replace each other in cmgo** (`Index` -> `replaceSource`), so a same-worktree "s1/s2 one label" case cannot reproduce upstream's setup through `Index`; the test setup entry would need a worktree field (`entry` has `Source, Content, Session` only) so the second row goes in another worktree, or insert rows directly. Allowed diffs go in `v2SearchKnown` plus `testdata/golden/V2-KNOWN-DIFFS.md` (a row id must appear there; a stale row fails). `TestGoldenV2` (`golden_v2_test.go:35-53`, `v2-tools.json`, 24 cases) is not the place.
- Store-level unit tests are easier: `internal/store/sources_test.go` (`TestResolveSourceOrder` :95, `TestResolveSourceCollision` :136, `TestPurgeSource` :203) build rows with `Index(Key{...Worktree...})`.

---

## T4 https -> non-https redirect refused (6383249b, #1462)

### A. Upstream v2.2.20

Fix 6383249b: `src/core/sandbox/fetch.ts` +2 lines, `docs/architecture/DEVIATIONS.md` (`D-1462-REDIRECT-DOWNGRADE-1`), `docs/architecture/modules/03-sandbox.md` step 5. Red commit 476813c8 adds three tests to `tests/prd8-index-search.test.mjs` (`describe "PRD-v2 section 8 / safeFetch"`), local HTTP server standing in for both schemes (the test patches `https.request` to the plain server and uses a public-looking test name `docs.parity.test` so the per-hop SSRF check still runs):

1. `#1462: a redirect from https to http is refused and the http hop is never requested`: `safeFetch("https://<host>/https-to-http")` rejects with `err.code === "FETCH_FAILED"` and `err.message` includes `ERR_REDIRECT_DOWNGRADE`; the server saw only `["https /https-to-http"]`.
2. `#1462: a redirect from https to https is followed`: body `page body`, `finalUrl === https://<host>/page`, seen `["https /https-to-https", "https /page"]`.
3. `#1462: a redirect from http to https is followed`: same body, `finalUrl` https, seen `["undefined /http-to-https", "https /page"]`.

Code `U:src/core/sandbox/fetch.ts:303-322` (safeFetch redirect branch):

```ts
if (STATUS_REDIRECT.has(status) && location !== undefined) {
  res.resume();
  if (hop >= FETCH_MAX_HOPS) throw fail("ERR_TOO_MANY_REDIRECTS");
  let next: URL;
  try { next = new URL(location, current); } catch (err) { throw fail(causeCode(err)); }
  // D-1462-REDIRECT-DOWNGRADE-1: once a hop is https, every later hop stays https (no plain-text downgrade).
  if (current.protocol === "https:" && next.protocol !== "https:") throw fail("ERR_REDIRECT_DOWNGRADE");
  current = parseUrl(next.href);
  continue;
}
```

- Order: hop cap, then `new URL(location, current)` parse, then the downgrade check (any non-`https:` target, not only `http:`), then `parseUrl` (which would reject non-http(s) with `ERR_INVALID_PROTOCOL`, fetch.ts:120-128). So an https -> `ftp:`/`file:` redirect now gives `ERR_REDIRECT_DOWNGRADE`; http -> `ftp:` still gives `ERR_INVALID_PROTOCOL`. The check runs before the new hop is resolved or requested (no DNS, no SSRF check, no request for the refused hop). http -> https and https -> https follow. No option or env var.
- Error: `fail(code)` = `new CtxError("FETCH_FAILED", { code })` (fetch.ts:96-98). Template `U:src/core/contracts/errors.ts:19`: `FETCH_FAILED: "Fetch failed: <code>. Fix: check the URL or proxy."`. `toLine()` fills `<code>`.
- Tool reply (`ctx_index` url): `U:src/core/tools/index.ts:112-115` `safeFetch(input.url, AbortSignal.any([ctx.signal, AbortSignal.timeout(EXEC_TIMEOUT_MS)]))`, handler catch at index.ts:185 `if (err instanceof CtxError) return { text: err.toLine(), isError: true, sandboxBytes: 0, ... }`. Reply: `Fetch failed: ERR_REDIRECT_DOWNGRADE. Fix: check the URL or proxy.` with `isError: true`.

### B. cmgo code that must change

- `internal/fetch/fetch.go:131-168` `(*Fetcher).follow(ctx, rt, u)` (takes an injectable `http.RoundTripper`, so a unit test can drive it without TLS; `Fetch` at :62-97 builds its own transport from `http.DefaultTransport` with no RootCAs hook, so `httptest.NewTLSServer` is not trusted through `Fetch`). Loop now: round-trip; non-3xx or no `Location` -> return; `hop == f.MaxRedirects` -> `fmt.Errorf("SSRF blocked: redirect chain exceeded %d hops", ...)`; `next, err := u.Parse(loc)` else `errors.New("SSRF blocked: invalid redirect Location: " + loc)`; `next.Scheme` not http/https -> `errors.New("SSRF blocked: redirect to non-http(s) scheme " + next.Scheme + ":")`; `u = next`. Same relative order as upstream (cap, parse, scheme). New check goes between parse and the scheme check, or after it (see open question 2): `u.Scheme == "https" && next.Scheme != "https"`.
- No error `Kind`: `fetch.Kind` (:20-26) is the content kind (`json|html|text`), not an error kind. Errors are plain `error` strings built by `follow`/`describe` (:171-200). `describe(err, hop)` passes non-SSRF errors through as `err.Error()`; the redirect errors above are returned from `follow` and wrapped by `describe` (`msg := err.Error()`, plus the DNS retry hint only for ETIMEDOUT/ENETUNREACH/EPERM). A new `errors.New("...")` from `follow` reaches the reply as is.
- Reply path: `internal/mcpserver/index.go:261-270` `indexURL` calls `d.Fetch.Fetch(ctx, url)`; on error `reply(fetchErrorText(url, err), true)`; `fetchErrorText` (:292-298): `fetch.ErrEmpty` -> `"Fetched <url> but got empty content"`, else `"Failed to fetch " + url + ": " + err.Error()`.
- Existing redirect replies today (cmgo, TS-fork wording, tests `internal/fetch/fetch_test.go:143-166`): `Failed to fetch <url>: SSRF blocked: redirect chain exceeded 5 hops`, `... SSRF blocked: redirect to non-http(s) scheme file:`, `... SSRF blocked: redirect to 169.254.169.254 (block)`, `... SSRF blocked: invalid redirect Location: http://%zz/`; scheme error `URL scheme "ftp:" not allowed (only http: and https:)` (`internal/mcpserver/fetchindex_test.go:129-131`). Tests use `wantErr(t, f, url, exactMessage)` and `httptest.NewServer` (http only; `TestFetchRedirectTargetsRevalidated` builds a server answering 301 with a `Location`).
- Goldens: `internal/fetch/golden_test.go` only covers HTML->Markdown; `testdata/golden/v2-index.json` has no url error case, so no golden changes unless one is added. A `KNOWN-DIFFS.md`/`V2-KNOWN-DIFFS.md` row is needed only if a golden case is added.

### C. Reply text, v2.2.7 vs v2.2.20 vs cmgo

- Upstream v2.2.7 and v2.2.20 use the same template `Fetch failed: <code>. Fix: check the URL or proxy.`; the only change is a new code value `ERR_REDIRECT_DOWNGRADE`, and https -> non-http(s) moves from `ERR_INVALID_PROTOCOL` (v2.2.7) to `ERR_REDIRECT_DOWNGRADE` (v2.2.20). For v2.2.7 an https -> http redirect was followed (no reply).
- cmgo does not copy the v2 `Fetch failed: <code>` text; it keeps the TS-fork text `Failed to fetch <url>: <message>` (CLAUDE.md: hooks, thresholds and other text match the TS fork; fetch errors are "other text"). So for a ported check the reply is cmgo's `Failed to fetch <url>: <new message>`; the message text is not fixed by upstream (open question 2).

---

## Open questions

1. T3 session id: upstream reads `_meta["claudecode/sessionId"]` then `CLAUDE_CODE_SESSION_ID`; cmgo uses `Deps.session()` (store `CurrentSession` by Claude Code pid, hook-fed). If a hook has not linked the session yet, `session()` is `""` and no scratchpad is found (long form has the same limit today). Keep as is (T3 only adds the short form), or also read `_meta` / env? The delta says only the lookup changes. I did not verify that Claude Code puts `claudecode/sessionId` in `_meta` on this machine.
2. T3 cache: cmgo keeps a found dir per session id and re-checks four dirs on every use (`roots.go:58-63`); upstream does not re-check a hit. cmgo's stricter behavior is kept; the same chain works for the short layout without edits.
3. T1: with scope `worktree`/`session` and a handle that names a row in another worktree/session, cmgo's `ResolveSource` falls back to the project (`InScope=false`). Today the label filter may still find a same-label row in the current worktree; with the id filter the result is zero hits and the "stored in scope project" hint (upstream behaves the same: `ids` plus the scope filter). Accept that as upstream parity?
4. T1/T2 structure: cmgo cannot make two same-label rows inside one worktree (`replaceSource`), so the upstream tests `snapshotPair` do not port as written; the cmgo tests must use two worktrees (Keys with different `Worktree`) and `scope:"project"`, or write rows directly. Decide where the id filter lives: new `SearchOpts.SourceID int64` (also touches `store/search.go:61-74` and the `replay_test.go:123` helper), a new `Timeline` parameter (signature at `timeline.go:35`; callers: `search.go:476` and `internal/store/timeline_test.go:38-55`), and `PurgeSource` branching on `p.Via == "handle"`.
5. T1/T2 scope of `via:"handle"`: upstream applies the id only when no stored label equals the text. Port exactly (`Pick.Via == "handle"`), including purge, where `ResolveSource(..., "project", ...)` is used with the project-wide scope (cmgo purge ignores worktree: unchanged).
6. JSON rows and H9 list: not in cmgo; no port needed. Should the spec say so explicitly, and should the ordered-read-then-fallback in `relevance()` (`search.go:173-199`: `none == len(queries) && pick.ID != 0 && pick.InScope`) stay as is? (It already reads by id.)
7. Golden for T1/T2: add to `v2-search.json` (needs a v2.2.20 scratch copy, the `"v2.2.7"` header and the count `19` in `TestGoldenV2Search` change) or only unit tests? A one-call-per-case golden can pin `ctx_search` by handle and the purge count, not "the other one survives". The golden `entry` struct would need a worktree field. Also, the cmgo ordered read for a handle of a row in another worktree is untouched.
8. T4 message wording: (a) cmgo style, e.g. `SSRF blocked: redirect from https to http` (sits next to the existing `SSRF blocked: redirect ...` family), (b) include upstream's code, e.g. `redirect downgrade refused (ERR_REDIRECT_DOWNGRADE)`. Upstream gives no cmgo text. Also whether an https -> `ftp:`/`file:` redirect keeps today's `redirect to non-http(s) scheme` message (check after the scheme check) or follows upstream (`DOWNGRADE` first). Existing test `TestFetchRedirectTargetsRevalidated` expects `file:` text over an http server, so either order passes it; only an https server shows the difference.
9. T4 test: `Fetch` cannot reach an https test server (no RootCAs injection). Use `follow()` with a fake `RoundTripper` that returns a 302 for an https URL, or add a test-only transport hook to `Fetcher`. Not decided.
