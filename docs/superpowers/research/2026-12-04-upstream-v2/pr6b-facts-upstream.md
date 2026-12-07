# PR 6b facts: upstream v2.2.7 search ranking inputs

Source: upstream clone, commit 593777a. Paths are under `src/core/`. Read only; nothing was run.

## 1. List depth and `full`

- The SQL fetches every match. There is no LIMIT in the porter SQL (`store/fts.ts:41-71`) or the trigram SQL (`fts.ts:76-86`). The comment says so: "both RRF rank lists run over that full set before LIMIT/OFFSET" (`fts.ts:25-26`).
- `offset` and `limit` act only in JS: `.slice(offset, offset + limit)` after fusion (`fts.ts:407`). Only the page bodies are loaded afterwards (`PAGE_ROWS`, `fts.ts:88-91`, `fts.ts:410-413`).
- So page and offset never change the list depth or the order. Only `limit` (5+1 for ctx_search, 20 for batch and decision) cuts the fused list.
- `full` is a subquery in the select list: `(chunks.rowid IN (SELECT rowid FROM chunks WHERE chunks MATCH :all)) AS full` (`fts.ts:44-47`). `:all` is the terms joined by one space (implicit AND). `:match` is the terms joined by ` OR ` (`fts.ts:381`).
- Porter SQL for scope session or worktree (`PORTER_MATCH` + `PORTER_RANK_BM25`, `fts.ts:41-52,66-70`):

```
WITH m AS (
  SELECT chunks.rowid AS rid, chunks.source_id AS source_id, chunks.session_id AS session_id,
         chunks.worktree AS worktree, chunks.ord AS ord, s.created_ts AS created_ts,
         bm25(chunks, 0, 0, 0, 0, 0, 1.0, 1.0) AS bm,
         (chunks.rowid IN (SELECT rowid FROM chunks WHERE chunks MATCH :all)) AS full
  FROM chunks JOIN sources s ON s.id = chunks.source_id
  WHERE chunks MATCH :match
    AND (:scope <> 'session' OR chunks.session_id = :session_id)
    AND (:scope <> 'worktree' OR chunks.worktree = :worktree)
    AND (:source IS NULL OR s.label = :source)
    AND (:ids IS NULL OR s.id IN (SELECT value FROM json_each(:ids)))
    AND (:source IS NOT NULL OR substr(s.label, -6) <> ' (raw)')
)
SELECT rid, source_id, session_id, worktree, ord, full, -bm AS score
FROM m
ORDER BY (session_id = :session_id) DESC, (worktree = :worktree) DESC, full DESC, score DESC, source_id DESC, ord ASC
```

- Scope `project` has the same `m`, then (`fts.ts:56-65`): `r` adds `ROW_NUMBER() OVER (ORDER BY full DESC, bm ASC, source_id DESC, ord ASC) AS rank_a` and `ROW_NUMBER() OVER (ORDER BY created_ts DESC, source_id DESC, ord ASC) AS rank_b`; the select has `1.0 / (:k + rank_a) + 1.0 / (:k + rank_b) AS score`, same ORDER BY. `:k` = `RRF_K` = 60 (`fts.ts:379`).
- The three scopes differ only in the two scope lines of the WHERE. The ORDER BY is the same in all, and in session scope the `session_id` tier is constant.
- Trigram SQL (`TRI_RANK`, `fts.ts:77-86`), same filters on `c.`:

```
SELECT t.rowid AS rid, c.source_id AS source_id, c.session_id AS session_id, c.worktree AS worktree, c.ord AS ord
FROM chunks_tri t JOIN chunks c ON c.rowid = t.rowid JOIN sources s ON s.id = c.source_id
WHERE chunks_tri MATCH :match AND <scope/source/ids/raw lines as above, c. prefix>
ORDER BY bm25(chunks_tri, 1.0, 1.0) ASC, c.source_id DESC, c.ord ASC
```

- Correction to pr6-facts: the first PR 6 doc says "Total = page size"; that holds only for the JS slice. Candidate lists are unbounded.

## 2. Typo correction storage

- Definition: `CREATE VIRTUAL TABLE chunks_vocab USING fts5vocab(chunks, 'row');` (`store/schema.ts:120`). Type is `'row'`: one row per term with columns `term`, `doc`, `cnt`. It reads the porter `chunks` table, all indexed columns merged (body and title).
- Created in migration v4 (`DDL_V4`, `schema.ts:108-121`; listed `schema.ts:39`), after `chunks_tri`. It is a view over the FTS index, so it stores nothing of its own and needs no maintenance. Migration v3 rebuilds `chunks` (`schema.ts:92-106`) before v4, so the vocab table always points at the porter table with `title`.
- Lookup SQL (`typoTerms`, `fts.ts:316,320`):
  - `SELECT 1 AS x FROM chunks_vocab WHERE term = ?` (is the stem present).
  - `SELECT term, doc, length(term) AS n FROM chunks_vocab WHERE length(term) BETWEEN ? AND ?`.
- The length filter is in SQL: the two parameters are `min(missing stem lengths) - 2` and `max(...) + 2` (`fts.ts:325-326`; `TYPO_MAX_DIST = 2`, `fts.ts:313`). It is one read for all missing stems. JS then keeps rows within `stem.length +- 2` per stem (`fts.ts:337-338`). The comment says there is no index on length (`fts.ts:317-318`), so each read walks the whole vocabulary.
- Note: lengths here use JS `.length` (UTF-16 units) for the window, while the `TYPO_MIN_LEN` check uses code points (`fts.ts:322`). `length(term)` in SQLite counts characters. Only matters for non-BMP text.
- The vocabulary is the whole index, not the scope: it ignores scope, source, session. Typo correction runs only when the porter list is empty (`fts.ts:386-390`).
- Selection (`fts.ts:340-345`): smaller distance, then larger `doc`, then smaller term (`<` on JS strings). `doc` is the fts5vocab document count.
- Query stems come from a throwaway in-memory porter FTS and `fts5vocab(q, 'row')` (`fts.ts:297-308`). Output order is vocab term order (alphabetical), not query order. So the corrected term list is sorted. Go should not keep query order there.

## 3. Titles

- `text` kind: no title. The text chunker emits `{ord, text, bytes}` only (`index/chunk.ts:339`). The insert stores `c.title ?? ""` (`fts.ts:169`). So the title is the empty string.
- `md` kind: heading path `A > B > C` of the heading stack at the chunk's section; `""` before the first heading (`chunk.ts:42,52-57`). Joined by ` > `. The heading line text is the heading's `text` (see `chunk.ts` `Heading`).
- Title is indexed in both tables: porter `chunks.title` (column 7) and `chunks_tri.title` (`fts.ts:24,93`; `schema.ts:92-100,113-119`).
- Ranking: porter `bm25(chunks, 0,0,0,0,0, 1.0, 1.0)` so body and title weigh the same (`fts.ts:45`, `TITLE_WEIGHT = 1.0` at `fts.ts:34`). Trigram `bm25(chunks_tri, 1.0, 1.0)` (`fts.ts:86`). A MATCH without a column filter searches both columns, so a title word makes a chunk match and score. This changes BM25 values (title tokens add to document length per column, and term frequency per column).
- The `full` AND subquery also matches on title plus body (`fts.ts:46`): a chunk with one word in the title and one in the body is `full`.
- Snippet: `highlight(r.body, q, ...)` uses the body only (`fts.ts:414,470-474`). The title is never read for a snippet.
- Reply line: `shownLabel(hit.label, hit.sourceId) + " #" + hit.ord + ": " + hit.snippet` (`tools/search.ts:344`). The title is never shown. `grep title` in `tools/search.ts`, `tools/batch.ts` and `store/snippet.ts` finds nothing.
- ctx_execute and ctx_batch output is `text`, so its titles are always `""`. Titles matter only for md sources (ctx_index md/html, file `.md`, url html/md).

## 4. Memory hits and `decision` (normal call, no memory files)

- Memory hits are built only from `readAutoMemory(ctx.project)` files (`search.ts:516`). With no files, `ms.rows` is `[]`, `mem` is `[]` (`search.ts:279-280`), and every branch is `mem.length === 0 ? content : mergeMemory(...)` (`search.ts:292,301`). So content hits pass through unchanged. The reply has no memory note.
- Scope `session` never reads memory files unless `source` is given (`search.ts:516`).
- Hits for an unnamed source, offset 0 only: `MEMORY_HITS = 2` (`search.ts:245-246`). Not in scope for cmgo unless it has memory files.
- `decision` source: label `"decision"` (`contracts/constants.ts:539`). A user label `decision` is stored as `decision (user)` (`constants.ts:540`; `tools/index.ts:44-47`). Decision chunks come from the hook: one chunk per decision, `max: MAX_CHUNK_BYTES` (`hooks/dispatch.ts:313-322`). They are normal `sources`/`chunks` rows, so ordinary queries find them like any other source (no filter excludes the label from a default search).
- With `source:"decision"`: page size is 20, not 5 (`search.ts:148-150`); an empty query lists rows by position through `LIST` (`fts.ts:423-438`: source id desc, ord asc; tier by session then worktree; `LIMIT :limit OFFSET :offset` in SQL), snippet `highlight(body, "", 800)`; the small-source share is off (`search.ts:309`: `total` is an empty map for decision).
- Same list path (`ftsListSource`) is the H9 fallback when `source` is set and no query word is in that source (`search.ts:160-170`). Not memory related.

## 5. ctx_batch search

- Call: `ftsQuery(db, q, "session", ctx.project, ctx.sessionId, SEARCH_PAGE_SIZE, 0, undefined, ownIds)` (`tools/batch.ts:197`). Scope `session`, limit 20 (`SEARCH_PAGE_SIZE`), offset 0, no `source`, `sourceIds = ownIds` (this call's output source ids; SQL `s.id IN json_each(:ids)`).
- Fallback: if that gives no hits (or there are no own ids), the same call without `ownIds`, whole session scope (`batch.ts:198`).
- Same ftsQuery pipeline: stopword drop, `full`, porter plus trigram fusion, typo correction. Snippet width 800.
- Not applied in batch: lean hits (`LEAN_HITS`, `search.ts:234-243`), small-source share, `Same as above:` line. Batch has its own `seen` set by `sourceId:ord` and a per-query byte share (`batch.ts:192-220`; see pr6-facts section 6). `replyHits` and `SMALL_SOURCE_SHARE` live only in `tools/search.ts`.
- Memory hits are not used in batch (`batch.ts` has no `memoryHits`; grep finds it only in `tools/search.ts`).

## 6. ctx_execute intent selection

- `select` calls `rankTexts(texts, intent)` with default mode `"all"` (`index/select.ts:40-41`). `rankQuery` (an "any" query) is a separate optional argument; the default call passes none.
- Match expression: `toMatch(q)` (`fts.ts:205-219`): split on JS whitespace and NUL; each word `"w"*`, quotes doubled; joined by a single space (implicit AND). No dedupe in all mode (only `toMatchAny` dedupes, `fts.ts:222-225`). No stopword drop: `rankTexts` never calls `searchTerms` (`fts.ts:616-639`).
- Stemming: yes. The scratch table is `fts5(body, tokenize = 'porter unicode61 remove_diacritics 2', content='')` (`fts.ts:601`). Query words are prefix terms, tokenized with the same porter tokenizer when MATCH runs.
- Score: `-bm25(r)` over a body-only table, one row per chunk, rowid = index + 1 (`fts.ts:602-603,634`). Score > 0 for matches, `0` for non-matches. Empty match string gives all zeros (`fts.ts:622`).
- Ties: sort by score desc, then `chunks[b].ord - chunks[a].ord`, so the later chunk first (`select.ts:46`). No match at all: all zeros, so ord desc.
- IDF is computed over the chunk set of this output only (the in-memory table), not the store.

## 7. Can gen-v2.mjs record the exact chunk list?

- Yes. The generator runs handlers directly with a real SQLite DB per case: `fresh()` makes `<root>/projects/<key>/context.db` (`tools/golden-gen/gen-v2.mjs:~262-272`), and the case's `ctx.project.dbPath` points at it. The DB is removed after each case (`rmSync(root...)`, near the end of the loop). So the data can be read just before that `rmSync`.
- Read with `node:sqlite`: `new DatabaseSync(ctx.project.dbPath, {readOnly: true})`, then:
  - `SELECT s.id, s.label, s.kind, s.session_id, s.worktree, s.created_ts FROM sources s ORDER BY s.id`
  - `SELECT source_id, ord, title, body FROM chunks ORDER BY source_id, ord`
- `chunks` is a normal (content-storing) FTS5 table, so SELECT of all columns works. The contentless one is `chunks_tri` only; it needs no recording because Go rebuilds it from `body` and `title`.
- Alternatively `openDb`/`ftsListSource` from `store/fts.ts`, but a raw SELECT is simpler and has no read-side effects.
- Obstacles:
  - The DB is created by `ctx_index` and the tools through their own `openDb`; the repo's `dbPath` is fine. Open the read handle after the call, with no WAL write.
  - `session` per setup entry is the case's `e.session ?? "gen"` (`storeSetup`). The chunk's `session_id` and `worktree` columns are stored per chunk; record them (see 8).
  - IDs: source ids are AUTOINCREMENT per fresh DB, so deterministic. Chunk rowids are not recorded in the golden today but are deterministic too.
  - The `search` case set only indexes small fixtures through `ctx_index` content. To compare ranking, new setup docs and multi-query cases must be added to `searchCases`; the generator needs no other change.
  - `created_ts` is wall-clock (`createdAt`); it is not deterministic between runs. Record it, or set the same value in the Go insert; project-scope ranking depends on its order only (see 8).
  - Setup creates chunks only through `ctx_index` content (`tool("ctx_index").handler`), so md and text kinds follow `hasMdStructure` (`tools/index.ts:35-57`). Hook-made sources (decision, `bash:` compaction) would need their own setup path.

## 8. Ranking and snippet inputs cmgo may not store per chunk

- `created_ts` per source: used by project-scope RRF `rank_b` (`fts.ts:44,61`). Not used for session or worktree scope. Ties broken only by `source_id DESC, ord ASC`. In v2, `rank_b` is by `created_ts DESC`, then `source_id`.
- `session_id` per chunk: tier = 2 if equal to the current session (`fts.ts:403`), and the session filter uses `chunks.session_id` (`fts.ts:49,81`), not `sources.session_id`. In v2 the chunk copy is the source's value at insert (`fts.ts:170`), so both are equal unless a source is moved. A Go store that filters by `sources.session_id` gives the same result.
- `worktree` per chunk: same pattern: filter and tier use `chunks.worktree` (`fts.ts:50,82,403`). Chunks of one source share the value at insert.
- `agent`: stored per chunk and source (`fts.ts:24,122,170`) but never read by ranking, snippet or reply (grep in `fts.ts` shows insert only). Not needed.
- `source_id` itself: tie-break `source_id DESC` at every level (`fts.ts:55,86,404`). Cmgo must keep source ids monotonic with creation order, as AUTOINCREMENT does. A reused id after purge would change ties.
- `ord`: tie-break ASC; also the `#<ord>` in the reply line.
- `label`: the skip of labels ending ` (raw)` when no `source` is given (`fts.ts:36-37`); needs the label in SQL.
- `sources.bytes_total`: small-source share cap (`search.ts:223-232`).
- `title`: see 3. If cmgo stores no title, md heading words are missing from the index and BM25 differs.
- Chunk rowid: fusion keys on it (`fts.ts:394-401`), and porter and trigram rows must share one rowid. Cmgo's equivalent must join the two lists by one chunk key.
- Not found: any use of `accessed_ts` or `created_at` in ranking.
