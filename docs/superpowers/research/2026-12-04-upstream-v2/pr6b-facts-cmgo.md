# PR 6b facts: cmgo ranking, titles, vocabulary, goldens, replay baseline

Read-only research, 2026-12-06, branch upstream-v2-storage. Part A is code. Part B is counts and method only.

## A1. Ranking and snippet callers

Store core:
- `SearchWithFallback` internal/store/fallback.go:21. Default limit 3 (fallback.go:13). With `Scope` set or `Offset` > 0 it calls `pooled` (fallback.go:26, pool 200 at fallback.go:37), else `relevance` (fallback.go:29).
- `pooled` fallback.go:43: ranks the pool, sorts by tier (session, then worktree), cuts the page. `withOrd` fallback.go:68 fills `Ord` from the rowid range.
- `relevance` fallback.go:93: `rrfSearch`, then `rerank`; on zero hits it fuzzy-corrects each word and retries once.
- `rrfSearch` internal/store/search.go:206: porter `ftsSearch("chunks", SanitizeQuery)` plus trigram `ftsSearch("chunks_trigram", SanitizeTrigramQuery)`, fused by reciprocal rank. Key is `source::title` (search.go:226), or the chunk rowid when scoped or paged.
- `ftsSearch` SQL search.go:196: `bm25(table, 5.0, 1.0)` and `highlight(table, 1, char(2), char(3))`. This is the only `highlight()` use.
- `rerank` search.go:248: title, proximity and phrase boosts. The title boost reads `r.Title` (search.go:270).
- `SanitizeQuery` search.go:98, `SanitizeTrigramQuery` search.go:117. Called by `rrfSearch` (search.go:208, 213) and `RankChunks` (search.go:385).
- `RankChunks` search.go:383: scores the chunks of one source with the porter table.
- `ExtractSnippet` internal/store/snippet.go:17: reads the `\x02/\x03` markers from `highlight()`.
- Fuzzy: `fuzzyCorrect` fallback.go:119 reads `vocabulary` (fallback.go:135); 256-entry LRU cache (fallback.go:13, store.go:41-42).

Callers by path:
- ctx_search relevance: `searcher.search` internal/mcpserver/search.go:151 calls `SearchWithFallback` (search.go:156) with scope default "worktree" (search.go:87), so it always takes the pooled path. Hit line is `<source> #<ord>: <snippet>`; `ExtractSnippet` at search.go:162, capped by `capBytes`. Limit is `searchReplyHits+1` (search.go:18, 178).
- ctx_batch: `answerQueries` internal/mcpserver/batch.go:200. First `SearchWithFallback` on the batch label, exact, project key only (batch.go:209); if empty, a second call with scope session, or worktree without a session id (batch.go:214). Snippet at batch.go:230 only when the chunk is not in `own`.
- ctx_execute preview: internal/mcpserver/execute.go:194 calls `RankChunks(sourceID, intent)`; `pickChunks` execute.go:235 picks chunks by score within a byte budget. No SearchWithFallback, no snippet.
- Session-events search: `sessionEvents` search.go:206 uses `SessionEventsForSearch` internal/store/memory.go:16, a `LIKE` per term. No FTS, no ranking, no snippet.
- Timeline: `Timeline` internal/store/timeline.go:35. No ranking.
- Statusline, state block, doctor: no ranking. The grep for all names above found no caller in `internal/stats`, `internal/state`, `internal/doctor`. Doctor only runs `ProbeFTS5` (internal/doctor/checks.go:49, store/health.go:20).
- Hooks (`hookcmd`) do not search. `posttooluse` only indexes (hookcmd.go:322, `IndexBashOutput`).
- Ctx_resume, ctx_index, ctx_purge: no ranking.

## A2. Chunk titles

Who makes chunks (non-test callers):
- `ChunkSpans`: ctx_execute (execute.go:186), ctx_batch (batch.go:80), ctx_index content (index.go:194).
- `ChunkMarkdown`: ctx_index (index.go:196, 279).
- `ChunkJSON`, falling back to `ChunkPlainText`: ctx_index url (index.go:275-276).
- `ChunkPlainText`: ctx_index (index.go:281) and the Bash compact hook (hookcmd.go:322).
- tsimport reads TS titles verbatim (tsimport/read.go:221-229).

Titles:
- `ChunkSpans` chunk_spans.go:20: first non-blank line, trimmed, cut to 80 UTF-16 units (`chunkTitleMaxChars`, chunk_text.go:18); else "Output" (chunk_spans.go:23-30). Every span is one chunk, so a long output has many chunks with the same title.
- `ChunkPlainText` chunk_text.go:30: blank-line sections use the first line (chunk_text.go:48), else "Section N" (:50). Line groups use the first line (:73), else "Lines a-b" (:75), "Output" for the one-chunk case (:64). Oversized parts get "(n)" or "(n.m)" (chunk_text.go:119-152).
- `ChunkMarkdown` chunk_markdown.go:35: heading path joined with " > " (`buildTitle` :134-146), "Untitled" when none (:139); split parts get " (n)" (:74).
- `ChunkJSON` chunk_json.go:32: key path joined with " > ", "(root)" for the top (chunk_json.go:124-126); array batches via `jsonBatchTitle` (:230).

Where a title is used or shown:
- Index: `Section{Title}` is built at store/index.go:103 and stays in `IndexResult.Sections` (index.go:32). The grep finds no reader. ctx_index replies (index.go:206, 288) print counts and a handle only, so the "Indexed Sections" list is not shown to the model today.
- Search reply lines: `hit` has label, id, ord and snippet only (search.go:131-136). The title is not shown.
- Batch sections: `## <query>` heading plus snippets (batch.go:221-240). No title.
- Source cards: no `Title` use in internal/mcpserver (grep `\.Title`, empty).
- Titles affect ranking only: FTS column 0 at weight 5.0 (search.go:197), `rerank` title boost (search.go:270-283), and the RRF fold key `source::title` (search.go:226).
- `SourceChunks` index.go:260 returns the title; `pickChunks` ignores it.

## A3. The vocabulary table

Schema: `CREATE TABLE vocabulary (word TEXT PRIMARY KEY)` store.go:63 (migration 1, never edited).

Writers:
- `insertSource` store/index.go:212 (`INSERT OR IGNORE`), when `vocab` is true. Callers: `Index` (resets the fuzzy cache at index.go:134-135) and `ImportSource` (import.go:117-123).
- `IndexBashOutput` skips it on purpose (bashcompact.go:14-15).

Readers:
- `fuzzyCorrect` fallback.go:135 only. Nothing else (`purge.go:31` says vocabulary is kept; stats, doctor, state do not read it).

Removing it would break:
- ctx_search typo recovery (`relevance` fallback.go:104-110); the corrected query is never tried.
- Tests: `TestFuzzyCorrectGolden`, `TestFuzzyCacheLRU`, a typo case near fallback_test.go:74 (store/fallback_test.go:21, 36); `TestIndexVocabularyAndFuzzyCacheReset` (index_test.go:80); `TestVocabWords` (index_test.go:12); `TestIndexBashOutputSkipsVocabularyAndCountsTheCall` (bashcompact_test.go:10); import_test.go:112-116 (vocabulary hit 1); purge_test.go; store_test.go; storage_bench_test.go.
- tsimport/fixture_test.go:108, 131 create the TS `vocabulary` table in a TS fixture. The importer does not read it (`tsimport/read.go` has no vocabulary query), so TS import data is not affected. `ImportSource` re-derives words from chunk text.
- Goldens: no JSON golden holds vocabulary; the TS `fuzzyCorrect` expected values live in the Go test (fallback_test.go:24).
- Size on the live copy: 81,024 words for 2,272 chunks (see B).

## A4. Store goldens

- `chunks.json`: `TestGoldenChunks` (store/golden_test.go:99), `TestGoldenDistinctiveTerms` (golden_test.go:121); `goldenStore` (golden_test.go:85) uses it too.
- `sanitize.json`: `TestGoldenSanitize` (golden_test.go:144).
- `search.json`: `TestGoldenSearch` (golden_test.go:166). Builds a store from the corpus with the TS chunkers, runs `SearchWithFallback` with no scope, compares `source::title` keys. It skips `q30` (golden_test.go:176) because `contentType` is gone.
- `snippets.json`: `TestGoldenSnippets` (golden_test.go:219), `ExtractSnippet` per max length.
- Generators: tools/golden-gen/gen.mjs:118, 124, 141-142.
- KNOWN-DIFFS.md refers to them only in text: the ID forms (KNOWN-DIFFS.md:9-10), `search:q30` removed (:11-14), and the HTML note that chunks follow `chunks.json` (:83-84). No table row names a `chunks:`, `sanitize:`, `search:` or `snippet:` case. No row would go stale if the four files were deleted, but the ID-form text would need an edit.
- The surface design says the store-level `search.json` cases stay until PR 6 (docs/superpowers/specs/2026-12-04-cmgo-upstream-surface-design.md:239-240).
- `v2-search.json` and `v2-tools.json` are separate; mcpserver goldens do not cover ranking bodies (V2-KNOWN-DIFFS.md:32-33).

## B5. Transcript extraction

- Scanned ~/.claude/projects/*/*.jsonl and */subagents/*.jsonl, files modified after 2026-11-06, tool_use name `mcp__cmgo__ctx_search`, deduped by tool_use id, timestamp >= 2026-11-06. 2,142 files matched the mtime filter.
- 373 calls, 1,151 queries, 88 sessions, 65 distinct cwds.
- Empty-string queries: 0. Calls without queries: 0.
- `scope` was never passed (373 of 373 absent); the transcripts predate the scope parameter, or it was not used.
- `source` set in 309 calls (83%). `offset` never used. `sort` timeline in 27 calls, relevance in 1. `limit` in 193. `contentType` in 3 (a removed parameter), `query_scope` in 1.
- Saved to `<scratch>/pr6b/replay-inputs.jsonl` (141 KB; fields id, ts, cwd, session, input). Local only.
- Script: `<scratch>/pr6b/extract.py` (run with `python3 -I`).

## B6. Replay baseline

Copy: `sqlite3 ... ".backup"` gave `<scratch>/pr6b/live.db`, 122 MB. The live DB is schema v7 (branch opens it as v9). It holds 146 sources, 2,272 chunks, 81,024 vocabulary words, 10 projects. (`-readonly` with several `-cmd` args failed with "unable to open database file"; single queries on the copy worked.)

Harness: `<scratch>/pr6b/zz_replay_test.go.txt` (a copy; the file was removed from the repo, `git status` shows only another agent's untracked pr6b-facts-upstream.md). To reuse it, copy to internal/store/zz_replay_test.go and run
`REPLAY_DB=<live.db> REPLAY_IN=<replay-inputs.jsonl> go test ./internal/store -run TestZZReplay -count=1 -v`.

Method:
1. Copy the DB to `t.TempDir()`, `store.Open` (migrates to v9).
2. For each call: skip `sort:"timeline"` (27 calls; no ranking path).
3. Identity from the transcript cwd: `config.Resolve(cwd)` gives key and worktree; the session is the transcript session id.
4. If the key is not a project in the DB (174 of 373 calls), use scope "project"; otherwise scope "worktree", as ctx_search does by default.
5. With `source`: `ResolveSource(k, scope, source, true)`, then `SearchOpts.Source` = resolved label, `SourceExact` true, as `searcher.answer` does. If it does not resolve, run the query with no source (marked fallback).
6. Call `SearchWithFallback(q, SearchOpts{Project, Worktree, Session, Scope, Limit: 6})`, the same as search.go:154-156 with offset 0. Time each call with `time.Now`.

Results (two runs, same counts):
- 297 of 309 calls with `source` did not resolve. Labels are from sources that are purged or replaced since. So the with-source path has 0 replayed queries; its 809 queries ran without a source filter. This baseline does not test source-scoped ranking.
- 1,073 queries run; 607 had zero hits (57%); mean hits 2.40 (max 6). The zero-hit rate is inflated by the missing sources and the changed index, so compare 6b before and after on the same DB copy, not against what the model saw then.
- Time per query: p50 21.2 to 21.5 ms, p95 75.9 to 77.5 ms, max about 180 ms. Whole run about 30 s. The cost includes the fuzzy pass on zero-hit queries (81k-word vocabulary scan by length band).
- Not recorded: per-query hit lists. For a ranking compare, 6b should also dump `(source, chunk rowid)` of the top hits per query before and after, to a local file.
- Earlier-facts files not re-read for this note: pr6-facts-cmgo.md, pr6-facts-live.md.
