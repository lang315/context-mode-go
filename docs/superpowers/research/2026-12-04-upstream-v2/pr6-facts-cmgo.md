# PR 6 facts: cmgo search pipeline (branch upstream-v2-stats)

All paths are under /Users/lang/GolandProjects/github.com/lang315/context-mode-go. Measurements ran in a scratch copy on an M1 Pro with temp dirs. No real home was touched.

## 1. Ranking

- `ctx_search` calls `Store.SearchWithFallback` (internal/mcpserver/search.go:156). Default limit is 3 (internal/store/fallback.go:16). The reply asks for `searchReplyHits+1` = 6 per query (search.go:18, 174).
- Porter query: `SanitizeQuery` strips `'"(){}[]*:^~`, drops AND/OR/NOT/NEAR, dedupes case-insensitively, drops stopwords unless all are stopwords, quotes each term, joins with ` OR ` (internal/store/search.go:57, 95-110, 78-92). Empty gives `""`.
- Trigram query: `SanitizeTrigramQuery` strips `"'(){}[]*:^~`, needs total length >= 3 and per-word length >= 3, else returns "" and the trigram search is skipped (search.go:58, 114-131).
- Tables: `chunks` is FTS5 `'porter unicode61'`, `chunks_trigram` is FTS5 `'trigram'`. Columns: title, content, source_id UNINDEXED, content_type UNINDEXED (internal/store/store.go:56-62).
- BM25 weights: `bm25(table, 5.0, 1.0)`, so title 5, content 1. Query is `ORDER BY rank LIMIT ?` joined to `sources` (search.go:159-162). `RankChunks` uses `-bm25(chunks, 5.0, 1.0)` (search.go:390).
- RRF: `rrfK = 60` (search.go:54). Each list contributes `1/(60+i+1)` per hit, i is the 0-based position (search.go:232, 235). Each list fetches `max(limit*2, 10)` (search.go:208). Porter is folded first, then trigram. Sort is stable by score desc. `Rank = -score` (search.go:240-245).
- Fold key (PR 2b): `source::title` on the plain path. On a scoped or paged search (`Scope != ""` or `Offset > 0`) the key is the chunk rowid, so two chunks with one title never fold (search.go:227-230).
- Rerank after RRF: title boost, proximity, phrase (search.go:251-314). Title weight 0.3, or 0.6 for `Code` chunks (278-281). Terms are query words of >= 2 UTF-16 units, stopwords removed unless none remain (253-263). Proximity is `1/(1+minSpan/len(content))`, only with >= 2 terms (297). Phrase is `0.5*min(1, adjacentPairs/4)` with gap 30 (298). Sort by boost desc, then Rank asc (303-308).
- Fuzzy fallback: only when RRF gives 0 results (fallback.go:81). Words are lowercased, >= 3 UTF-16 units, non-stopword (86-90). Each is replaced by the closest `vocabulary` word. Max edit distance: <=4 chars 1, <=12 chars 2, else 3 (178-186). Candidates are vocabulary words within length +-maxDist (130). LRU cache of 256 words (fallback.go:13, 120-173). The query is retried once if the corrected string differs (101-108). Vocabulary is not filled by bash compaction (index.go:191, `vocab=false`).
- Pooled path (scoped or paged): `searchPool = 200` candidates are ranked (fallback.go:38, 44). The page is sorted stable by tier: session match -2, worktree match (or '') -1 (49-59). Page is `res[Offset:Offset+Limit]` (63).
- Scope SQL (search.go:43-50, 140-154): `session` is `session_id = ? AND ? <> ''`; `worktree` is `worktree IN (?, '')`; `project` adds nothing. Project filter is always applied. Source filter is exact label or `LIKE ... ESCAPE '\'`.
- `ctx_search` default scope is "worktree" (search.go:80). On the plain path (no scope, no offset) there is no tiering: `ctx_search` always passes a scope, so it always takes the pooled path (search.go:152).
- `ctx_batch` calls `SearchWithFallback` with limit 20 (batch.go:22, 205): first with `Source: label, SourceExact` and no scope (plain RRF path), then if empty with scope `session` (or `worktree` when no session) (batch.go:198-212).
- Ord: `withOrd` runs one `count(*) FROM chunks WHERE source_id=? AND rowid<?` per returned hit (fallback.go:67-74).

## 2. Snippets

- `ExtractSnippet(content, query, maxLen, highlighted)` in internal/store/snippet.go:17. Window is 300 UTF-16 units each side of a match (snippet.go:10, 58). Overlapping windows merge (59-61).
- Whole content is returned when `len <= maxLen` (snippet.go:19).
- Match positions come from FTS `highlight(table, 1, char(2), char(3))` markers (search.go:160; snippet.go:23-42). Fallback: indexOf of query words longer than 2 chars (43-50). No match gives `content[:maxLen] + "\n…"` (51-53).
- Windows are joined by `"\n\n"`. A leading `…` is added when the window does not start at 0, a trailing `…` when it does not reach the end (73-78, 82). Total is capped by `maxLen` (68-71).
- Size is not 1500 B. `snippetMaxBytes = 800` (internal/mcpserver/batch.go:25), then `capBytes(..., 800)` (search.go:162).

## 3. ctx_search reply format (v2 style, not the old TS style)

- There is no `--- [origin | ts | source] ---` header and no `### title` line in the current code: not found in internal/mcpserver/search.go. Hits are plain lines.
- Per query: `Query "<q JSON-quoted>":` (search.go:259), then one line per hit: `<label or handle+[label (N B): preview…]> #<ord>: <snippet>` (264, 494-503). At most 5 hits per query (searchReplyHits, search.go:18, 261).
- Budget: `outputCap = 16384` (internal/mcpserver/strict.go:18). A hit is kept whole; if the next line plus a reserved paging line per query would pass the cap, that query and all later ones get a More: line (search.go:236-276).
- Footer: `More: ctx_search({queries:["a","b"], scope:"worktree", source:"x", offset:5})`. Queries that stop at one cursor share one More: line (search.go:236-238, 277-288, 474-487).
- Empty result: `No hits in scope "<scope>" across <n> source(s).` (search.go:301). Past offset: `No more hits past offset <o> in scope "<scope>" across <n> source(s).` (304). Named source stored elsewhere: appends `Source "<s>" is stored in scope "<wider>": ctx_search(...) searches it.` (319). Unknown source: `Source "<s>" is not a stored source in scope "<scope>".` plus `Stored sources, newest first: ...` or the ctx_index hint (323-344). That unknown-source case sets isError.
- Name with no query word in the named source: ordered read, `Source <name> in order, bytes <a>-<b> of <total>:` then the text, then `More: ctx_search({queries:[""], ...offset:N})` (search.go:369-411).
- Empty queries with a source: source card `Source s<id>: label N B, N chunk(s), N B of <kind>.` (search.go:356).
- `session-events` source: `sessionEventsSource` (search.go:43). Reply lines use `hit{category, 0, event id, data}` so a line is `<category> #<id>: <data up to 800 B>`, newest first, up to 6 per query (search.go:204-223). `scope:"session"` with no session id gives zero hits (207-210).
- Timeline mode (`sort:"timeline"`): `[<ISO ts>] <label> #<seq> <first line>`, 20 rows per page, footer `more: ctx_search({..., sort:"timeline", after:<ms>})` (search.go:417-470, 17, 19).

## 4. Chunkers

- `ChunkMaxBytes = 4096` (internal/store/chunk_markdown.go:19).
- `ChunkMarkdown(text, 4096)`: splits on H1-H4 headings and horizontal rules, keeps fenced code whole, title is the heading path, oversize is split on paragraphs (chunk_markdown.go:35-130; `joined > maxBytes` at 56, 82). No overlap. It drops blank lines between sections, so callers keep the raw text (mcpserver/index.go:195-196).
- `ChunkPlainText(text, 20)`: three modes (internal/store/chunk_text.go:30-85). (a) 3-200 blank-line sections, each under 5000 B: one chunk per section, title is first line cut to 80 chars (14-22, 46-52). (b) Whole text if it fits 4096 B, title "Output" (63-66). (c) Else windows of 20 lines with step `20-2` = 18, so a 2-line overlap (21, 70). Oversize is split in `splitOversizedPlain` (119).
- `ChunkJSON(text, 4096)`: walks objects, title is the key path joined with ` > `; arrays are batched under 4096 with an identity-field title (internal/store/chunk_json.go:27-32, 123-156, 172-231). On error or no chunks callers fall back to `ChunkPlainText(.,20)` (chunk_json.go:30; mcpserver/index.go:275-276).
- `ChunkSpans(text, 4096)`: line-aligned pieces of at most maxBytes whose concatenation is the text. No overlap. A longer line is cut at UTF-8 boundaries. Title is the first non-blank line cut to 80 (`chunkTitleMaxChars`, chunk_text.go:18), else "Output" (internal/store/chunk_spans.go:10-55).
- Who uses what:
  - `ctx_execute` not-fit path: ChunkSpans (mcpserver/execute.go:186).
  - `ctx_batch`: ChunkSpans per command block (mcpserver/batch.go:78), `IndexSerial` with prefix `ctx_batch:` (87).
  - `ctx_index` `content`/`path`: ChunkSpans, or ChunkMarkdown when the item kind is `md` (`HasMdStructure` for content, mcpserver/index.go:93; chunking at 194-197). HTML is converted to Markdown first (187-193).
  - `ctx_index` `url`: JSON gives ChunkJSON, HTML gives ChunkMarkdown, else ChunkPlainText (mcpserver/index.go:273-282).
  - Bash compaction: `ChunkPlainText(output, 20)` (internal/hookcmd/hookcmd.go:322).
  - `cmgo import`: no re-chunking, chunks are stored as TS wrote them (internal/store/import.go:96).

## 5. ctx_batch reply budget and the deferred share overflow

- Share: `share = (16384 - fixed) / len(queries)`; `fixed` = footer length plus exit and notice lines (+1 each) (internal/mcpserver/batch.go:113-120). It was copied from v2 `U:batch.ts:191-220` (plan 2a:421).
- Per query, `answerQueries` starts `used = len("## "+q)+1` and adds each hit's `len(text)+1`; a hit that would pass `share` is skipped (batch.go:214-239). Own chunks are shown whole, other-source hits as an 800 B snippet (224-227). A chunk already shown is not repeated (221).
- Deferred note: "batch per-query share overflow (PR 6)" is in the memory file upstream-v2-sync.md (2026-12-05 line) and the spec line 33 of docs/superpowers/specs/2026-12-04-cmgo-upstream-surface-design.md lists the "small-source share cap" for PR 6. Neither says what overflows. From the code, these are not counted in `share`:
  1. The `## <q>` head itself is never checked against `share`. With many queries, heads alone pass 16384 (a head is up to 256+4 B; longer queries use `## query N`, batch.go:215-217).
  2. `No hits.` and `No new section.` are appended without a budget check (batch.go:240-245).
  3. When the unseen chunks fit `len(footer)+1` they are appended raw, beyond share (batch.go:141-145).
  4. Division is integer, so the sum of shares is under the budget, not over it; the overflow comes only from 1-3.
- Safety net: `reply()` cuts the whole text at `outputCap` with `capBytes` (strict.go:403-405). So an overflow does not exceed 16384 B. It silently drops the tail: later queries' sections and the footer (batch.go:146 appends it last).
- "Not found": a test that pins the overflow. `TestBatchLongQuery` and others exist (internal/mcpserver/batch_test.go), but I did not read them for an overflow case.

## 6. ctx_execute not-fit preview

- Constants: `execPreviewBytes = 4096`, `outputCap = 16384`, `labelMaxChars = 80`, `echoMaxBytes = 256` (internal/mcpserver/execute.go:23-25, 24; strict.go:18).
- `fits = len(head)+1+len(echo)+len(combined) <= 16384` (execute.go:174). Direct reply when `intent == ""` and fits (175-180).
- Otherwise the output is indexed as `ctx_execute:<first line of code, 80 code points>` with ChunkSpans (execute.go:179-186, 213-216). Chunks are scored with `RankChunks` = `-bm25(chunks,5.0,1.0)` for the intent, OR-joined (execute.go:195; search.go:384-403).
- Budget: `(fits ? 16384 : 4096) - len(head) - 2 - len(more)` (execute.go:180-185). `head` is `exit <code> · <n> B` (execute.go:202-204). `more` is `ctx_search({queries:[<intent JSON or ...>], source:<label JSON>})` (execute.go:219-225).
- `pickChunks` (execute.go:227-270): sort by score desc, ties to the later chunk (240-246); cost is the chunk bytes minus one trailing `\n`, plus 1 after the first (250-254); a chunk that does not fit is skipped and sets `skipped` (255-257). Picked chunks are joined in rowid order with `\n` (262-269). If any was skipped, `\n` + `more` is appended (197-199).
- Why a full 4096 B chunk can never show when the output does not fit: the preview budget is 4096 minus head (about 15 B), minus 2, minus `more` (about 60-300 B). That is always under 4096, while a ChunkSpans chunk may be exactly 4096 B (chunk_spans.go:29). So a max-size chunk fails `used+cost > budget` and is skipped. Spec: docs/superpowers/specs/2026-12-04-cmgo-upstream-surface-design.md:78. I did not find a note in the 2a plan that says this in words; the reasoning is from the code.

## 7. Trigram rowid mapping cost

- Code: `ftsSearch`, after a `chunks_trigram` query, runs one query per row (internal/store/search.go:187-199):
  `SELECT rowid FROM chunks WHERE source_id = ?1 ORDER BY rowid LIMIT 1 OFFSET (SELECT count(*) FROM chunks_trigram WHERE source_id = ?1 AND rowid < ?2)`.
- Why slow: `source_id` is `UNINDEXED` in both FTS5 tables (store.go:56-62), so neither subquery has an index. Each row costs a scan of `chunks_trigram` for the count and a scan of `chunks` for the OFFSET. Cost per search is rows x table size. Rows is `max(limit*2,10)`; on the pooled path limit is 200, so 400 rows (search.go:208; fallback.go:38, 44).
- The note "123 ms pooled at 20k chunks" is only in the memory file upstream-v2-sync.md; it is not in the repo docs.
- No existing benchmark for it: `func Benchmark` in internal/store is not found (the only one in the repo is `BenchmarkHookPersisted1MiB`, internal/hookcmd/persisted_test.go:316).
- My measurement (scratch test, synthetic repetitive chunks, one project, limit 400, trigram search with mapping versus the same SQL without mapping):

| Shape (20k chunks) | trigram query only | with mapping | mapping cost |
|---|---|---|---|
| 200 sources x 100 chunks | 175 ms | 297 ms | about 120 ms |
| 2 sources x 10,000 chunks | 171 ms | 1,359 ms | about 1.19 s |

- So the 123 ms figure matches the many-small-sources case. Cost grows with chunks per source because the per-row scan is not bounded by the source. It is linear in rows (limit 10 gave about 25 ms and 30 ms of mapping).
- The trigram raw query itself took about 170 ms for my repetitive content. That number is an artifact of the synthetic data (every chunk matches) and is not a claim about real data.

## 8. posttooluse bash compact latency

- Path: `postToolUse` -> `compactBash` (internal/hookcmd/hookcmd.go:243, 261-331). Threshold default 5120 B (compact.MinBytes). Store write is `IndexBashOutput`: `replaceSource`, `insertSource` (chunks, then chunks_trigram, no vocabulary), `source_text` insert, 2 stats upserts, commit (internal/store/bashcompact.go:19-56; index.go:18-30, 155-211).
- Bench limit: 25 ms for the 20 KB case (bench/hook-latency.py:33, 13). The bench payload is 560 lines of about 36 B (bench/hook-latency.py:205).
- In-process measurement (scratch bench, same payload, temp CMGO_DIR, 100 runs, warm file cache): 11.4 ms per fire. It does not include process start, Go runtime init, or the first wasm module compile in a fresh `cmgo-hook` process. That is where the rest of the 26-28 ms p95 must be; I did not measure a fresh process because running cmgo-hook was out of scope. Not found: a cold-start figure.
- CPU profile split (share of the 11.4 ms, from pprof cum):
  - `IndexBashOutput` 68%. Within it: `replaceSource` 27% (two DELETEs that scan the whole FTS tables, since `source_id` is UNINDEXED, even when there is nothing to delete), commit 22%, `insertSource` 16% (the FTS inserts for both tables).
  - `Store.Close` 12%.
  - Opening the store (`OpenWith`) 6%; a warm open+close alone is 0.8 ms.
  - `compact.Text` 3%.
  - Chunking: `ChunkPlainText` on this payload takes 39 microseconds, under 1%.
  - Vocabulary: not run (`vocab=false`, index.go:191).
  - About 70% of CPU samples are inside `pread` of DB pages (go-sqlite3 vfs `ReadAt` via the checksum VFS), i.e. page reads in the table scans, not fsync. The DSN sets `synchronous(NORMAL)` with WAL (store.go:~230), so a commit does not fsync the main file each time.
- Scaling: `replaceSource` cost grows with total chunk rows in the DB (full scans of `chunks` and `chunks_trigram`). My bench DB had about 100 small sources. A real DB with thousands of chunks will be slower. Not measured.

## 9. Tests that pin ranking and chunking

Golden files (testdata/golden/):
- `search.json`: TestGoldenSearch, TestSearchWithFallbackGolden, TestRRFRerankGolden (internal/store/golden_test.go:166; fallback_test.go; search_test.go). Cases `search:qNN`.
- `snippets.json`: TestGoldenSnippets, TestExtractSnippetGolden (store/golden_test.go; snippet_test.go).
- `chunks.json`: TestGoldenChunks, plus chunk_markdown_test.go, chunk_text_test.go, chunk_json_test.go, chunk_spans_test.go.
- `sanitize.json`: TestGoldenSanitize, TestSanitizeGolden (query building only).
- `v2-search.json`: TestGoldenV2Search (internal/mcpserver/golden_v2_search_test.go:25). Setup uses ChunkSpans. Allowed diffs in `V2-KNOWN-DIFFS.md` (v2SearchKnown, empty map at line 22).
- `v2-index.json`: golden_v2_index_test.go (index replies; chunk counts depend on chunker).
- `v2-tools.json`: golden_v2_test.go (execute/batch; V2-KNOWN-DIFFS.md:32-33 says ranking-dependent bodies are not covered by goldens).
- `KNOWN-DIFFS.md` lists allowed store diffs; `search:q30` is dropped (KNOWN-DIFFS.md:11-14). A listed diff that disappears fails the test (CLAUDE.md).

Unit tests that depend on ranking or chunking: internal/mcpserver/search_test.go (TestSearchHits, TestSearchMoreGrouped, TestOrderedReadOffsetPastHits), execute_test.go (TestPickChunks), batch_test.go (TestBatchReplies, TestBatchLongQuery, TestBatchFallsBackToProject, TestBatchFallbackSession), index_test.go, internal/store/index_test.go, search_test.go (TestSearchResultChunkID), internal/hookcmd/compact_test.go (TestHookPostToolUseBashCompact), internal/store/bashcompact_test.go. I did not run them against a changed ranking.
