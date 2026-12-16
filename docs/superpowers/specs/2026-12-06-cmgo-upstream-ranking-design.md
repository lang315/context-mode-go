# cmgo upstream sync PR 6b: v2 ranking, snippets and reply shaping

Date: 2026-12-06. Branch `upstream-v2-ranking`, stacked on `upstream-v2-storage` (PR 6a, #27). Decisions Q112-Q115 and Q131-Q144 (§13).

Facts:
- `docs/superpowers/research/2026-12-04-upstream-v2/pr6-facts-upstream.md` (v2 pipeline, cited as F6 §n)
- `pr6b-facts-upstream.md` (cited as F6b §n)
- `pr6b-facts-cmgo.md` (cmgo callers, replay baseline)

v2 source: the v2.2.7 clone at `/private/tmp/claude-501/-Users-lang-GolandProjects-github-com-lang315-context-mode-go/cff559b8-5989-4128-92c0-af594c0b533c/scratchpad/upstream-v2`. Paths below are under its `src/core/` and cited as `U:`. Read it; never run npm, node or its scripts outside a scratch copy (§10).

## 1. Goals

- `ctx_search` ranks, cuts snippets and shapes its reply as v2.2.7 does. A v2 golden on identical chunks must match byte for byte, apart from listed differences.
- Search without diacritics matches Vietnamese text. Today `porter unicode61` (remove_diacritics 1) does not match `tieng viet nghiep` to `tiếng việt nghiệp`; v2's `remove_diacritics 2` does (checked with sqlite3).
- Fewer empty search sections on real queries (gate §11).

Non-goals:
- Chunkers stay cmgo's (Q108). The one exception is titles (§6).
- No memory hits: cmgo has no memory-file search.
- No `source:"decision"` list.
- The `ctx_execute` preview keeps OR ranking (§8).
- `ctx_batch` keeps its share rules (§8).

## 2. Query terms (v2 `toMatch`, `searchTerms`, `trigramMatch`)

Port of F6 §1:
- Split the query on JS whitespace and NUL.
- Dedupe the words. Drop v2's stopwords, using v2's list, compared lowercase (`U:store/fts.ts:229-236`). If every word is a stopword, keep them all.
- Each word becomes `"w"*`, with `"` doubled. That is prefix match: `config` matches `configuration`.

From those words:
- **Porter match:** the terms joined by ` OR `.
- **`full`:** the terms joined by a space (implicit AND).
- **Trigram match:** split by blank tokens and drop stopwords (keep all if only stopwords). Keep words of 3 or more code points. When there are 2 or more words and they total 3 or more characters, also add the whole query (words joined by one space). Quote each part and join with ` OR `. An empty result means no trigram list.

These replace `SanitizeQuery` and `SanitizeTrigramQuery` in the search path. FTS5 syntax characters are inert inside quotes, so the old character stripping goes.

## 3. Ranking (v2 `ftsQuery`)

Port of F6 §1 and F6b §1.

- Porter SQL:
  - BM25 `bm25(chunks, 1.0, 1.0)`: title 1.0, content 1.0 (cmgo's column order is title, content).
  - `full` is `chunks.rowid IN (SELECT rowid FROM chunks WHERE chunks MATCH :all)`.
  - Joined to `sources` for scope, project, source label and the `(raw)` skip.
- Trigram SQL: `bm25(chunks_trigram, 1.0, 1.0)`, with the 6a join to `chunks` by rowid and `source_id`.
- **No LIMIT on either list** (Q133). Both fetch every match, and the fused list is cut in Go. As in v2 (`U:store/fts.ts:41-91, 410-413`), the lists select only rowid, `source_id`, the tier columns, `full` and the score. Title, content and `indexed_at` are loaded afterwards, only for the page slice (`offset .. offset+limit`).
- Scope filters stay cmgo's: `session` is the source's `session_id`; `worktree` is `worktree IN (?, '')`; `project` adds no filter. The project filter always applies.
- Porter list order: `(session match) DESC, (worktree match) DESC, full DESC, score DESC, source_id DESC, rowid ASC`. For `session` and `worktree`, score is `-bm25`. For `project`, score is v2's inner RRF:
  - `1/(60+rank_a) + 1/(60+rank_b)`.
  - `rank_a` orders by `full DESC, bm25 ASC, source_id DESC, rowid ASC`.
  - `rank_b` orders by `sources.indexed_at DESC, source_id DESC, rowid ASC`. v2 uses `created_ts`; cmgo has whole seconds (Q134).
- Trigram list order: `bm25 ASC, source_id DESC, rowid ASC`.
- Fusion per chunk rowid: `s = 1/(60+i+1)` from the porter position `i`, plus `1/(60+j+1)` from the trigram position `j`. A trigram-only chunk has `full` false and porter rank "infinite".
- Final sort: `tier DESC` (session match counts 2 when `Session` is not empty; worktree match counts 1 when `Worktree` is not empty, a `''` worktree row of an older binary included; summed), `full DESC`, `s DESC`, porter rank ASC, `source_id DESC`, `rowid ASC`. Then `offset` and `limit`.
- Removed: cmgo's rerank (title, proximity and phrase boosts), the 200-candidate pool, the `source::title` fold, and the separate plain path. Every search runs the path above. `ctx_batch` passes its own options (§8).

## 4. Typo correction (v2)

Port of F6 §1 and F6b §2.
- It runs only when the porter list is empty.
- The query words are stemmed with the store's porter tokenizer: a throwaway in-memory FTS5 table with the same tokenizer string, as v2 does.
- A stem with 5 or more code points that is not a term in `chunks_vocab` is "missing". It takes the nearest vocabulary term within Levenshtein distance 2.
  - Candidates: `SELECT term, doc FROM chunks_vocab WHERE length(term) BETWEEN ? AND ?`, from min-2 to max+2.
  - Ties: higher `doc`, then the smaller term.
- If any stem changed, the porter query runs again with the corrected `"term"*` terms. The trigram list keeps the original query.
- The reply never says a correction happened.
- Removed: `fuzzyCorrect`, its LRU cache, and every `vocabulary` read and write.

## 5. Migration 10

Appended to `migrations`. SQL only:

```sql
CREATE VIRTUAL TABLE chunks_v10 USING fts5(
  title, content, source_id UNINDEXED, content_type UNINDEXED,
  tokenize = 'porter unicode61 remove_diacritics 2');
INSERT INTO chunks_v10 (rowid, title, content, source_id, content_type)
  SELECT rowid, title, content, source_id, content_type FROM chunks;
DROP TABLE chunks;
ALTER TABLE chunks_v10 RENAME TO chunks;
INSERT INTO chunks (chunks) VALUES ('optimize');
CREATE VIRTUAL TABLE chunks_vocab USING fts5vocab(chunks, 'row');
DELETE FROM vocabulary;
```

- Rowids are copied, so the 6a invariants hold. The trigram table is unchanged.
- The `vocabulary` table is emptied but kept, so older binaries keep working (§5.1). New code never reads or writes it.
- Measured on a copy of the live DB (v9, 2,269 chunks):
  - With the sqlite3 CLI: 0.10 s, all rowids kept, `integrity_check` ok, `chunks_vocab` 14,776 terms. `vocabulary` had 81,024 words.
  - Through the Go store (ncruces, SQLite 3.53.4): 137 ms. `fts5vocab` is available. After the migration, an older-style `vocabulary` insert and read work, a new `Index` keeps the shared rowid join complete, and `tieng viet nghiep` matches `tiếng việt nghiệp`.

### 5.1 Older binaries

A `serve` from #21-#23, PR 5 or 6a keeps running until its session restarts:
- On a v10 DB it does not migrate.
- It inserts chunks with the same columns, so the new tokenizer indexes them.
- It still writes and reads `vocabulary`, which exists and is empty, so its fuzzy fallback finds fewer words.
- Its `bm25(chunks, 5.0, 1.0)` queries still work.

Restart every session after `cmgo install`, as before.
- The store's porter tokenizer string becomes one constant. It is used by the table and by the stemming table of §4.

## 6. Titles (Q132)

- `ChunkSpans` and `ChunkPlainText` give every chunk the title `""`. This matches v2's text chunks.
- `ChunkMarkdown` keeps the heading path. `ChunkJSON` keeps the key path for valid JSON; invalid JSON falls back to `ChunkPlainText`, so its titles are `""` too.
- Titles are never shown to the model (F6b-cmgo §2), so this changes ranking only: a span's first line no longer counts twice.
- Old rows keep their titles until they age out. There is no migration for them.
- The TS golden `chunks.json` keeps the old titles for these chunkers. Goldens are TS output and are never edited by hand (CLAUDE.md), so each affected case gets a `KNOWN-DIFFS.md` row (`chunks:title-empty`).

## 7. Snippets (v2 `buildSnippet`, Q137)

Port of `U:store/snippet.ts` as described in F6 §2:
- Constants: 800 B (`SNIPPET_MAX_BYTES`) and 2048 B (`SNIPPET_CODE_MAX_BYTES`).
- Terms: identifier words count whole at weight 2 and per part at weight 1. Inside code blocks the whole-word weight doubles.
- Blocks: a fenced block (closed or not) is one block; other text splits on blank lines.
- Scoring: BM25-style block score with K1 1.2 and B 0.75. The best block wins, and the first one on a tie.
- Growth: add whole neighbour blocks while they fit. A window that contains a fence may reach 2048 B.
- Long blocks: a prose block over budget gives the best whole-line window. A single long line is clipped at spaces, on code points.
- Oversize fence: opener line, best lines, closer line, then `\n[lines a-b of N]`.
- If no term matches, the 5+-character terms are shortened (v2's typo step) and the match retried.
- No ellipsis anywhere.

It replaces `ExtractSnippet` for `ctx_search` hits and for another source's hits in `ctx_batch`. The FTS `highlight()` call goes. `snippetMaxBytes` (800) stays the cap.

## 8. Callers that keep cmgo rules

- **`ctx_batch`** (F6b §5): ranking runs §3 with scope `session` (or `worktree` with no session) and limit 20, first restricted to this batch's own source, then over the scope. Batch keeps its per-query share and `seen` set. It has no lean hits, no small-source cap and no `Same as above:`, as in v2.
- **`ctx_execute` preview** (Q136): it keeps OR ranking of the intent over the source's chunks. v2 ranks ALL words, which with 1024 B chunks usually matches no chunk and falls back to the tail. The terms come from §2 (prefix `"w"*`, v2 stopwords, joined by ` OR `), and the BM25 weights become 1.0, 1.0. Known diff `execute:intent-or`.
- **Session-events search** (`LIKE`) and timeline: unchanged.

## 9. ctx_search reply shaping (Q114)

The reply format (`Query "<q>":`, `<label> #<ord>: <snippet>`, `More:` lines, the 16384 cap with a reserved `More:` per query, empty-result texts) is already v2's from 2b. Added, from F6 §3 (`U:tools/search.ts:220-375`):
- **Lean hits:** when the top hit is `full`, show 3 hits, then keep adding hits while the next one is also `full`, up to 5. Otherwise show the page (5). Hits not shown go behind `More:`.
- **`Same as above:`:** a hit already printed for an earlier query in this call (same source and ord) is not printed again. The query block ends with `Same as above: <label> (chunk <ord>,<ord>); <label> (chunk <ord>)`, with labels grouped and in v2's order and text.
  - The line is budgeted like a hit line, keeping the `More:` reserve. When it does not fit, it is left out whole. v2 lets the 16384 cap cut it mid-line, losing any `More:` after it (known diff `ranking:same-above-budget`).
- **Small-source cap** (Q138): per source, the bytes of its hit lines (each line's bytes + 1) must stay at most `bytes_total * 0.5 * (qi+1) / n`.
  - `n` is the number of queries; `qi` is the 0-based query index.
  - `bytes_total` is the sum of the source's chunk byte lengths, as v2 computes it (`reserveSource` sums `c.bytes`; checkpoint 0 measured it). For span chunks it equals the text length; for Markdown it is a little smaller, because blank lines between sections are dropped.
  - The first new hit of a source in each query is always allowed.
  - On overflow, the rest of that query's hits go behind `More:`.

Label display (handles, long labels) is unchanged from 2b.

## 10. Goldens (Q131, Q140)

- `tools/golden-gen/gen-v2.mjs` gains ranking cases. For each case it records, before cleanup:
  - v2's chunk list (`SELECT source_id, ord, title, body FROM chunks`);
  - the sources (`id, label, kind, session_id, worktree, bytes_total`), in creation order.

  v2's `bytes_total` is the sum of its chunk bytes (checkpoint 0), which equals the sum of the dumped chunk bodies.
  - v2's `ctx_search` reply.

  The run is in a scratch copy of the clone, with Node 24 and `HOME`, `CLAUDE_CONFIG_DIR`, `CONTEXT_MODE_DATA_DIR` and `CLAUDE_PROJECT_DIR` all in scratch, as in earlier PRs. Output: `testdata/golden/v2-ranking.json`.
- **Cases** cover:
  - scope session, worktree and project;
  - tier order;
  - `full` against partial matches;
  - a trigram-only hit;
  - a typo correction;
  - prefix match;
  - lean hits;
  - `Same as above:` across queries;
  - the small-source cap;
  - a fenced code snippet over 800 B and under 2048 B, and an oversize fence with its line marker;
  - a long single line;
  - diacritics;
  - offset paging and `More:`.
- A Go test, `TestGoldenV2Ranking`, inserts the recorded chunks verbatim, keeping their order, titles, sessions and worktrees. A store test helper writes given chunks through `insertSource`. The test then compares the `ctx_search` reply.
  - Source ids may differ, so handles are compared after mapping.
  - Allowed differences go in `V2-KNOWN-DIFFS.md` as `ranking:` rows.
- The TS goldens `search.json`, `snippets.json` and `sanitize.json` and their tests are removed. `chunks.json` stays (§6). `KNOWN-DIFFS.md` drops its notes about the removed files.

## 11. Replay gate (Q139)

- **Harness:** `internal/store/replay_test.go`, a test skipped unless `REPLAY_DB` (a DB copy) and `REPLAY_IN` (JSONL of `ctx_search` inputs) are set.
  - It copies the DB into `t.TempDir()` and opens it, which migrates it.
  - Each query runs through the call `ctx_search` uses. Identity comes from `config.Resolve(cwd)`; scope is the recorded `Input.Scope` when it is `session`, `worktree` or `project`, else `worktree` when that key exists in the DB, else `project`; limit 6.
  - Output: zero-hit count, error count (a query whose FTS call fails, kept apart from zero hits), mean hits, p50 and p95 time, and the top-1 and top-5 chunk lists, written to a file given by `REPLAY_OUT`.
  - No query or result text is committed.
- **Runs:** the reviewer runs it on the same live-DB copy with the base build (6a tip, using the method in `pr6b-facts-cmgo.md`) and with this branch. Base on 6a: 1,073 queries, 57% with zero hits, p50 21 ms, p95 76 ms.
- **Pass:**
  - no query errors;
  - the zero-hit rate is not higher than base;
  - p95 is at most 150 ms;
  - if p95 is over 150 ms, each list is capped at 1,000 rows, the cap is recorded as known diff `ranking:list-cap-1000`, and the gate runs again.
- **Reported in the PR:** mean hits, p50, top-1 and top-5 overlap with base.
- **Synthetic 20k-chunk benchmark (checkpoint A):** with about 1 KiB chunks, the 2-word phrase query takes 258 ms on base and 283 ms on this branch. Most of that cost is trigram `bm25` over every match, which base pays too. A 1,000-row cap per list saves only about 15% (240 ms), because `bm25` is still computed for every match before the LIMIT. So the cap is not applied; it would add a parity difference without fixing the cost. The replay p95 above stays the gate.
- **Limit, stated in the PR:** 297 of the 309 `source`-scoped calls name expired sources, so source-scoped ranking is not replayed.

## 12. Parity notes and docs

- `chunks_vocab` covers every project in cmgo's shared DB, while v2 keeps one DB per project. A correction can pick a term that only exists in another project's sources. This is accepted and listed as known diff `ranking:vocab-shared`.
- A query word with no indexable characters (for example `-`) becomes a quoted empty phrase. v2 has the same term builder, so cmgo follows whatever v2 returns for it. A golden case pins it, and the replay counts errors (§11).
- **CLAUDE.md** (edited by the reviewer at the end):
  - The first paragraph says ranking, snippets and reply shaping follow v2.2.7.
  - The Parity tests section replaces the TS search, snippet and sanitize goldens with `TestGoldenV2Ranking` and `v2-ranking.json`.
  - The Store paragraph names migration 10, `chunks_vocab` and the tokenizer.
- **README:** the install notes say to restart sessions after `cmgo install`.

## 13. Decisions

- **Q112.** Port v2 ranking, gated by a replay of real queries.
- **Q113.** Port v2 snippets.
- **Q114.** Port lean hits, `Same as above:` and the small-source cap.
- **Q115.** v2 goldens for ranking-dependent bodies.
- **Q131.** Goldens insert v2's chunk list verbatim. Execute and batch bodies are covered by unit tests.
- **Q132.** Span and plain-text chunks get title `""`.
- **Q133.** No list LIMIT, v2's sort, p95 gate with a 1,000-row cap as the fallback.
- **Q134.** Project scope uses v2's inner RRF, with `indexed_at` for recency.
- **Q135.** Migration 10: v2 tokenizer, `chunks_vocab`, `vocabulary` dropped, v2 typo correction.
- **Q136.** The `ctx_execute` preview keeps OR ranking (known diff `execute:intent-or`), with BM25 1.0/1.0.
- **Q137.** The v2 snippet replaces `ExtractSnippet` everywhere.
- **Q138.** Small-source cap with `bytes_total` computed at search time. Corrected at checkpoint 0: it is the chunk byte sum, as in v2, not the `source_text` length.
- **Q139.** Replay gate as in §11.
- **Q140.** TS goldens `search.json`, `snippets.json` and `sanitize.json` removed.
- **Q141.** Migration 10 empties `vocabulary` and keeps the table for older binaries (corrects Q135's drop).
- **Q142.** `chunks.json` title changes are `KNOWN-DIFFS.md` rows (`chunks:title-empty`), not hand edits.
- **Q143.** `chunks_vocab` is shared across projects; known diff `ranking:vocab-shared`.
- **Q144.** The `ctx_execute` preview builds its terms with §2 (prefix, v2 stopwords), joined by OR.
- **Q145.** The replay gate counts as passed: the branch had one more zero-hit query than base (1,011 against 1,010), and that query's base hits matched only the stopwords `how`/`it`, which v2 drops by design. No query lost a content-word hit; 0 errors; p95 22.3 ms against 86.0 ms.
