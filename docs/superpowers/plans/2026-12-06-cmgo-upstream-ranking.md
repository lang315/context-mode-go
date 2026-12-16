# cmgo upstream sync PR 6b: v2 ranking Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `ctx_search` ranks, snippets and shapes its reply as v2.2.7 does, and diacritic-free queries match Vietnamese text. A replay of real queries gates the change.

**Architecture:**
- Migration 10 rebuilds `chunks` with v2's tokenizer and adds `chunks_vocab`.
- One search function replaces `SearchWithFallback`'s internals with v2's `ftsQuery`:
  - term building, then porter and trigram lists with no LIMIT (ids and scores only);
  - fusion and sort, then bodies loaded for the page only;
  - typo correction when the porter list is empty.
- v2's block snippet replaces `ExtractSnippet`.
- `ctx_search` adds lean hits, `Same as above:` and the small-source cap.

**Tech Stack:** Go 1.27, ncruces go-sqlite3 (SQLite 3.53.4, FTS5, fts5vocab), Node 24 for golden generation in scratch only.

**Spec:** `docs/superpowers/specs/2026-12-06-cmgo-upstream-ranking-design.md`. Read all of it.

**Facts:** `docs/superpowers/research/2026-12-04-upstream-v2/pr6-facts-upstream.md` §1-§3, `pr6b-facts-upstream.md`, `pr6b-facts-cmgo.md`.

**v2 source to port from:** `/private/tmp/claude-501/-Users-lang-GolandProjects-github-com-lang315-context-mode-go/cff559b8-5989-4128-92c0-af594c0b533c/scratchpad/upstream-v2/src/core/`. Key files:
- `store/fts.ts` (terms, SQL, fusion, typo);
- `store/snippet.ts`;
- `tools/search.ts:220-375` (reply shaping).

The owner approved this plan on 2026-12-07.

## Global Constraints

- **Branch:** `upstream-v2-ranking`, base `9ca061a` (6a tip), with the spec commits on top. Do not push.
- **Migration 10:** append it with the exact SQL of spec §5, which uses `DELETE FROM vocabulary`, never `DROP`. Never edit an existing migration. `LatestSchema()` becomes 10.
- **6a invariants hold:** shared rowids, contiguous `first_chunk` ranges, deletes via `deleteSourceChunks`, and readers via `chunkFilter`.
- **Constants (spec):**
  - `RRF_K` 60;
  - BM25 1.0/1.0;
  - snippet 800 B, code 2048 B;
  - lean 3, page 5, extra 1;
  - small-source share 0.5;
  - typo min length 5, max distance 2;
  - tokenizer `porter unicode61 remove_diacritics 2`, which is one Go constant used by migration 10 and the stemming table.
- **Port v2 literally:** term building, SQL order, fusion, snippet and reply shaping. Where cmgo keeps its own rule (scope filter `worktree IN (?, '')`, label display, batch shares, execute OR ranking), the spec says so.
- **Known diffs:** each goes in `V2-KNOWN-DIFFS.md` (or `KNOWN-DIFFS.md` for `chunks.json`) in the same commit that creates it. The ids are `ranking:vocab-shared`, `execute:intent-or`, `chunks:title-empty`, and `ranking:list-cap-1000` only if the gate needs it.
- **Golden generation:** only in a scratch copy of the v2 clone, with `HOME`, `CLAUDE_CONFIG_DIR`, `CONTEXT_MODE_DATA_DIR` and `CLAUDE_PROJECT_DIR` all under scratch. Use Node 24 (nvm in scratch is fine) and `npm install --ignore-scripts`. Never run anything in the clone itself or in the TS repo.
- **Live install and DB:**
  - cmgo is installed live. Run binaries only with `CMGO_DIR`, `HOME` and `CLAUDE_CONFIG_DIR` in scratch.
  - Never read `~/.claude/cmgo`. The reviewer runs the replay on the live copy.
  - Never run `go install`, `cmgo install` on the real home, or `claude`.
- **`cmd/cmgo-hook`** must not import `mcpserver`, `executor`, `fetch` or `walk`.
- **Commits** are in English and end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Do not edit CLAUDE.md; send the text at checkpoint C.

## Review Focus

1. **Query words with no indexable characters, or FTS syntax** (`-`, `"`, `*`, `(`, `AND`, `NEAR`, `:`, a lone `'`): no FTS error ever reaches the reply; the result equals v2's for the same input. Test: `TestSearchOddWords` (Task 1), and golden cases in Task 7.
2. **A very common prefix term on a big DB** (20k chunks, a 2-letter word that matches most chunks): the search stays within the gate. Test: `BenchmarkSearchCommonPrefix` (Task 2), reported at checkpoint A and C.
3. **Case and diacritics mixed** (`Tiếng Việt`, `TIENG viet`, `tiếng việt` against stored `tiếng việt` and `Tiếng Việt`): all match both ways. Test: `TestSearchDiacritics` (Task 3).
4. **`Same as above:` for a hit that an earlier query left out because of the byte budget:** the later query still shows it in full, as in v2 ("a hit only left out earlier still shows later"). Test: `TestSameAsAboveSkippedEarlier` (Task 5).
5. **Small-source cap edge cases:** a source with no `source_text` (cap from the chunk sum); a source whose `bytes_total` is smaller than one hit line (its first hit in each query is still shown). Test: `TestSmallSourceCapEdges` (Task 5).

---

### Task 0: v2 ground truth first (spec §10)

Every later task tests against v2 output, so the generator comes first.

**Files:**
- Modify: `tools/golden-gen/gen-v2.mjs` (new sets `units` and `ranking`)
- Create: `testdata/golden/v2-units.json`, `testdata/golden/v2-ranking.json`, `internal/mcpserver/golden_v2_ranking_test.go`
- Modify: `internal/store` test helper (`export_test.go`) or an exported `IndexChunksForTest`, writing given chunks through `insertSource`. Pick the smaller one and say which.

**Interfaces:**
- `v2-units.json` holds pure-function cases, each `{fn, input, output}`:
  - `fn: "match"`: v2's `toMatch` / `searchTerms` / `trigramMatch` output (`{porter, all, trigram}`) for every Task 1 input and every Review Focus 1 input. When v2 throws or FTS5 rejects the match, record that as the output.
  - `fn: "snippet"`: `buildSnippet` output for each Task 4 body and query pair, through v2's `highlight` (800, with the 2048 code limit inside).
  - `fn: "typo"`: given a fixed vocabulary (`term`, `doc`) and query words, v2's corrected stems.
- `v2-ranking.json` holds one entry per ranking case:
  - the sources in creation order (`id, label, kind, session_id, worktree, bytes_total`);
  - the chunks (`source_id, ord, title, body`);
  - the `ctx_search` arguments, the session and worktree of the call;
  - v2's reply.
- The ranking cases are those of spec §10 plus the Review Focus 1 inputs. They include no ordered read and no source card: those paths would print the stand-in `source_text`.

- [ ] **Step 1: Extend `gen-v2.mjs`** with the `units` and `ranking` sets. For `ranking`, read v2's `chunks` and `sources` tables with `node:sqlite` before each case's cleanup. Run it in a scratch copy as Global Constraints say:
  `node tools/golden-gen/gen-v2.mjs <scratch v2 copy> testdata/golden/v2-units.json units`, then the same with `v2-ranking.json ranking`.
- [ ] **Step 2: Check `bytes_total`.** Report whether v2's `bytes_total` equals the source text length for the cases, as spec §10 assumes. If it does not, say what it is.
- [ ] **Step 3: Write `TestGoldenV2Ranking`.**
  - For each case: fresh store; insert the recorded sources and chunks in order with their session and worktree; store a `source_text` of length `bytes_total`.
  - Run `ctx_search` through the handler and compare with v2's reply after mapping `s<id>` handles by creation order.
  - Allowed diffs are `ranking:` rows in `V2-KNOWN-DIFFS.md`.
  - Until Task 7 it runs as an expected failure: it reports the mismatching case count, and fails if a case that passes is listed as a diff. Use one clearly named switch that Task 7 removes.
- [ ] **Step 4: Run** `go test ./internal/mcpserver -run TestGoldenV2Ranking -count=1`. Expected: PASS, with the mismatch count reported.
- [ ] **Step 5: Commit** `test: v2 unit and ranking goldens (generator, data, harness)`.

**Checkpoint 0** after Task 0. Report:
- the case counts per set;
- the `bytes_total` finding;
- the mismatch count of `TestGoldenV2Ranking` on 6a code.

### Task 1: Query terms (spec §2)

**Files:**
- Create: `internal/store/terms_v2.go`, `internal/store/terms_v2_test.go`

**Interfaces:**
- Produces:
  - `func searchTerms(q string) []string`: v2's `searchTerms`, i.e. JS-space/NUL split, dedupe, and v2 stopwords with keep-all-if-only-stopwords.
  - `type matchSet struct{ Porter, All, Trigram string }`.
  - `func buildMatch(q string) matchSet`. `Porter` is `"w"*` terms joined by ` OR `; `All` is the same terms joined by a space; `Trigram` is v2's `trigramMatch`, `""` when there is none. All three are `""` for a query with no terms.
  - `var v2Stopwords` copied from `U:store/fts.ts:229-236`.

- [ ] **Step 1: Write the failing tests.**
  - `TestBuildMatch`: every `fn: "match"` case of `v2-units.json`. `buildMatch` gives v2's `{porter, all, trigram}`. The inputs cover:
    - `config loader`;
    - `the a` (stopwords only);
    - `say "hi"`;
    - `ab cd`;
    - `tiếng việt`;
    - an empty string;
    - a tab and a no-break space between words;
    - a repeated word.
  - `TestSearchOddWords` (Review Focus 1): each of `-`, `"`, `*`, `(`, `AND`, `NEAR(x`, `a:b`, `'` builds a match that FTS5 accepts in `SELECT count(*) FROM chunks WHERE chunks MATCH ?` on a fresh store (no error), or builds `""`.
- [ ] **Step 2: Run** `go test ./internal/store -run 'TestBuildMatch|TestSearchOddWords' -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.** For an input where v2 records an FTS5 rejection (Task 0), cmgo returns zero hits for that query, never an error reply.
- [ ] **Step 4: Run** the tests. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): v2 search terms`.

### Task 2: Ranking engine (spec §3)

**Files:**
- Modify: `internal/store/search.go` (replace `ftsSearch`, `rrfSearch`, `rerank` and helpers), `internal/store/fallback.go` (`SearchWithFallback`, `pooled`, `relevance`, `withOrd`)
- Test: `internal/store/ranking_test.go` (new), existing search tests updated

**Interfaces:**
- Consumes: `buildMatch` (Task 1).
- Produces:
  - `func (s *Store) SearchWithFallback(query string, o SearchOpts) ([]SearchResult, error)` keeps its name and signature, so the callers stay unchanged. It runs v2's `ftsQuery`.
  - `SearchResult` gains `Full bool` (the chunk matches all terms) and `SourceBytes int64` (spec §9 `bytes_total`: `source_text` length, else the chunk sum). Both are filled for page rows.
  - `Highlighted` stays in this task, always `""`, because `highlight()` is gone. Task 4 deletes the field together with `ExtractSnippet`, so `mcpserver` compiles at every commit.
  - `SearchOpts.SourceExact` stays.

- [ ] **Step 1: Write the failing tests** in `ranking_test.go`:
  - `TestRankTierOrder`: the same text indexed in 3 sources (this session, other session in this worktree, another worktree). Scope `project` returns them in order: session, worktree, other. Two more cases:
    - With `Session` empty (no session linked yet), a source with `session_id` `''` gets no session tier. The tier test must keep cmgo's `? <> ''` guard from the scope filter.
    - With `Worktree` empty, `worktree` `''` rows get no worktree tier.
  - `TestRankFullFirst`: chunk X has both words; chunk Y has one word, many times. X comes before Y despite Y's higher BM25.
  - `TestRankPrefix`: query `config` finds a chunk containing only `configuration`.
  - `TestRankTrigramOnly`: a substring hit inside a word (e.g. `oadLi` in `loadList`) is returned, after any porter hits.
  - `TestRankProjectRecency`: scope `project`, two sources with equal BM25 and different `indexed_at`. The newer one comes first.
  - `TestRankTieBreak`: equal scores order by `source_id DESC`, then rowid.
  - `TestRankPageBodiesOnly`: `Limit 2` over 50 matching chunks returns 2 results with `Content` and `Title` filled. A test hook or query log shows that content was read for the page rows only. If no hook exists, assert it with `EXPLAIN`-free timing in the benchmark below instead, and say which in the report.
  - `TestRankFullAndSourceBytes`: `Full` and `SourceBytes` are right for a source with `source_text` and for one without.
  - `BenchmarkSearchCommonPrefix` (Review Focus 2): 20k chunks of distinct generated text, `Limit 6`, scope `worktree`. Two sub-benchmarks:
    - `short`: one 2-letter word that prefixes a word in most chunks (porter only).
    - `phrase`: two common 3+-letter words, so the trigram list and its whole-query phrase run too.

    Report ns/op on base (6a tip) and branch at checkpoint A. **Verdict:** if either sub-benchmark on the branch is over 150 ms per op at 20k chunks, apply the 1,000-row cap per list (spec §11 fallback) with known diff `ranking:list-cap-1000`, and report both numbers.
- [ ] **Step 2: Run** them. Expected: FAIL.
- [ ] **Step 3: Implement** the spec §3 SQL:
  - Port v2's `PORTER_MATCH`, `PORTER_RANK_*` and `TRI_RANK` shape (`U:store/fts.ts:41-91`) onto cmgo's columns, joining `sources` for the scope, project and source filters. The `(raw)` skip applies unless `Source` is set.
  - Fuse and sort in Go (`U:store/fts.ts:394-407`), then load title, content, `indexed_at`, ord (6a's `first_chunk` rule) and `SourceBytes` for the slice.
  - Delete `rerank` and its helpers, the pool, the `source::title` fold, and the separate plain path.
  - `RankChunks` is handled in Task 6; leave it compiling.
- [ ] **Step 4: Run** `go test ./internal/store ./internal/mcpserver -count=1`.
  - Expected: the new tests PASS.
  - TS goldens `search.json`, `snippets.json` and `sanitize.json` may fail now. Do not edit them; Task 7 deletes them. Mark their tests with `t.Skip("removed in Task 7")` in this commit.
  - Other failures in tests that pinned cmgo's old order: update them to the v2 order, and list each one with the reason at checkpoint A.
- [ ] **Step 5: Commit** `feat(store): v2 ranking: unlimited lists, fusion and sort, page bodies`.

### Task 3: Migration 10 and typo correction (spec §4, §5, §5.1)

**Files:**
- Modify: `internal/store/store.go` (migration 10, tokenizer constant), `internal/store/index.go` (stop vocabulary writes), `internal/store/fallback.go` (remove `fuzzyCorrect`, its cache and `levenshtein` if unused)
- Create: `internal/store/typo.go`
- Test: `internal/store/storage_test.go` or a new `typo_test.go`

**Interfaces:**
- Produces:
  - `const ftsTokenize = "porter unicode61 remove_diacritics 2"`.
  - `func (s *Store) correctTerms(words []string) ([]string, bool, error)`: v2's typo step (`U:store/fts.ts:297-349`). `SearchWithFallback` calls it when the porter list is empty.
- [ ] **Step 1: Write the failing tests:**
  - `TestMigration10`: `openAtVersion(t, path, 9, seed...)` with 3 sources. After `Open`:
    - `user_version` 10 and `LatestSchema() == 10`;
    - same chunk rowids and `source_id`s as before;
    - the shared-rowid join is complete;
    - `chunks_vocab` exists and has rows;
    - `vocabulary` exists and is empty.
  - `TestOldBinaryAfterMigration10`: on a v10 DB, the PR 6a writer SQL (`INSERT OR IGNORE INTO vocabulary`, chunks plus trigram inserts with automatic rowids) and the old fuzzy read (`SELECT word FROM vocabulary WHERE length(word) BETWEEN ? AND ?`) run without error. A search finds the old-style source.
  - `TestSearchDiacritics` (Review Focus 3): stored `Tiếng Việt nghiệp vụ` and `tiếng việt`; the queries `tieng viet`, `TIENG Viet`, `tiếng việt` and `nghiep` each find both.
  - `TestTypoV2Units`: every `fn: "typo"` case of `v2-units.json`, through `correctTerms` with the recorded vocabulary inserted.
  - `TestTypoCorrection`: indexed `configuration loader`; query `configuraton` (missing `i`) returns the chunk. Query `xyzzyq` (no near term) returns nothing. A 4-letter typo is not corrected (min length 5). Ties prefer the higher `doc`, then the smaller term.
  - `TestNoVocabularyWrites`: after `Index`, `vocabulary` has 0 rows.
- [ ] **Step 2: Run** them. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Migration 10 verbatim from spec §5.
  - Stemming uses an in-memory FTS5 table created with `ftsTokenize`, on a separate in-memory connection, or a TEMP table on the store connection; say which in the report.
  - Remove the vocabulary write path, `fuzzyCorrect`, its LRU, and the fields on `Store`.
  - Update the ~8 tests that read `vocabulary` (`pr6b-facts-cmgo.md` §3).
- [ ] **Step 4: Run** `go test ./internal/store -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): migration 10: v2 tokenizer and chunks_vocab; v2 typo correction`.

**Checkpoint A** after Task 3. Report:
- the diff stat;
- each new test, red then green;
- the list of old tests whose expected order changed, with reasons;
- `BenchmarkSearchCommonPrefix` on base and branch at the same load;
- `go vet ./...` and `go test ./... -count=1`.

### Task 4: v2 snippet (spec §7)

**Files:**
- Modify: `internal/store/snippet.go` (replace `ExtractSnippet` with `Snippet`)
- Test: `internal/store/snippet_test.go` (rewrite)

**Interfaces:**
- Produces: `func Snippet(body, query string, maxBytes int) string`, a port of `buildSnippet(body, snippetTerms(words), 800)` with the code limit 2048 inside it (`U:store/snippet.ts`, `U:store/fts.ts:470-474`). It returns a contiguous slice of `body`, except for an oversize fence, which gets its `[lines a-b of N]` marker.

- [ ] **Step 1: Write the failing tests.** Each expected output is worked out by reading `U:store/snippet.ts`.
  - `TestSnippetV2Units`: every `fn: "snippet"` case of `v2-units.json` gives v2's output byte for byte. The cases below are also in that file; their asserts here only name the behaviour.
  - `TestSnippetBestBlock`: three paragraphs; the query matches the second. Returns the second paragraph, grown with whole neighbours while the result is ≤ 800 B.
  - `TestSnippetFenceUnder2048`: a 1,500 B fenced block that matches is returned whole.
  - `TestSnippetFenceOversize`: a 6 KB fence returns opener, best lines, closer, and `\n[lines a-b of N]`, within 2048 B.
  - `TestSnippetLongLine`: one 5 KB line is clipped at spaces, on code points, to ≤ 800 B, with no `…`.
  - `TestSnippetIdentifierWeight`: `loadConfig` matches `load_config` parts and prefers the whole-symbol block.
  - `TestSnippetTypoRetry`: no exact term; a shortened 5+-character term matches.
  - `TestSnippetNoMatch`: v2's behaviour for no match.
  - `TestSnippetEmpty`: `""` gives `""`.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement** `Snippet`. Replace the callers at `mcpserver/search.go:162` and `batch.go:230`. Remove `ExtractSnippet` and `SearchResult.Highlighted`. Remove the `capBytes(..., snippetMaxBytes)` wrap if `Snippet` already bounds the size; keep the cap if a fence can reach 2048 (spec §7).
- [ ] **Step 4: Run** `go test ./internal/store ./internal/mcpserver -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): v2 block snippets`.

### Task 5: ctx_search reply shaping (spec §9)

**Files:**
- Modify: `internal/mcpserver/search.go` (`relevance`, `hitsReply`)
- Test: `internal/mcpserver/search_test.go`

**Interfaces:**
- Consumes: `SearchResult.Full`, `SearchResult.SourceBytes` (Task 2).
- Port `relevance` and `replyHits` (`U:tools/search.ts:220-375`): lean hits, the dedupe set across queries with its `Same as above:` line, the small-source cap, and the reserve. cmgo's `More:` line, label display and budget code stay where they already match v2.

- [ ] **Step 1: Write the failing tests:**
  - `TestLeanHits`: top hit `full` and 6 hits, with the 4th not full. The block shows 3. With hits 1-5 all full, it shows 5. With a non-full top hit, it shows 5.
  - `TestSameAsAbove`: two queries that hit the same chunk. The second block omits it and ends with v2's `Same as above: <label> (chunk <ord>)` text. Grouping for 2 chunks of one source and 1 of another follows v2's format.
  - `TestSameAsAboveSkippedEarlier` (Review Focus 4): the first query's line for chunk C is left out by the budget, so the second query prints C in full.
  - `TestSmallSourceCap`: a 400 B source and 3 queries. Hit-line bytes per source stay within `400*0.5*(qi+1)/3`, the first hit per query is always shown, and the rest go behind `More:`.
  - `TestSmallSourceCapEdges` (Review Focus 5): a source without `source_text` uses the chunk sum; a source smaller than one hit line still shows its first hit in each query.
- [ ] **Step 2: Run.** Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/mcpserver -count=1`. Expected: PASS. Update existing search tests whose expected text changes, and list them at checkpoint B.
- [ ] **Step 5: Commit** `feat(mcpserver): lean hits, Same as above, small-source cap`.

### Task 6: Titles, execute preview, batch (spec §6, §8)

**Files:**
- Modify: `internal/store/chunk_spans.go`, `internal/store/chunk_text.go` (title `""`), `internal/store/search.go` (`RankChunks`), `internal/mcpserver/batch.go` (search options if needed)
- Modify: `testdata/golden/KNOWN-DIFFS.md` (`chunks:title-empty` rows), `testdata/golden/V2-KNOWN-DIFFS.md` (`execute:intent-or`, `ranking:vocab-shared`)
- Test: chunker tests, `execute_test.go`, `batch_test.go`

**Interfaces:**
- `RankChunks(sourceID int64, query string) (map[int64]float64, error)` keeps its signature. Its terms become `buildMatch(query).Porter` (prefix, v2 stopwords, OR), its BM25 becomes `bm25(chunks, 1.0, 1.0)`, and it reads the source's range through `chunkFilter`.

- [ ] **Step 1: Write the failing tests:**
  - `TestSpanTitlesEmpty` and `TestPlainTextTitlesEmpty`: every chunk title is `""`. Markdown and JSON titles are unchanged (existing tests).
  - `TestRankChunksPrefix`: intent `config` scores a chunk with `configuration` above 0.
  - `TestExecutePreviewShowsChunks` (6a) still passes.
  - `TestBatchFiveQueriesShowOwnOutput` (6a) still passes. A batch query whose hit is in another source shows a `Snippet`.
- [ ] **Step 2: Run.** Expected: FAIL on the title and prefix tests.
- [ ] **Step 3: Implement.**
  - Titles `""` in `ChunkSpans` and `ChunkPlainText`.
  - The `RankChunks` change.
  - Batch keeps limit 20, own source first, then scope `session` (or `worktree` with no session); no lean, cap or dedupe text.
  - For every `chunks.json` case whose title now differs, add a `chunks:title-empty` row listing the case ids, and update the KNOWN-DIFFS test so the list is enforced.
  - Delete code with no caller left: `SanitizeQuery`, `SanitizeTrigramQuery`, `quoteOr`, `dedupeTokens`, `levenshtein` and `maxEditDistance` if `typo.go` has its own, plus anything else `grep` shows unused. Their only tests go in Task 7 with the TS goldens; delete the ones that test only removed code here.
- [ ] **Step 4: Run** `go test ./... -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: empty span titles; execute preview uses v2 terms`.

**Checkpoint B** after Task 6. Report:
- the diff stat since A and test output;
- for one fixed corpus, the rendered `ctx_search` reply of a 3-query call before (6a tip) and after, trimmed to 40 lines each.

### Task 7: Ranking golden passes; TS goldens go (spec §10)

**Files:**
- Modify: `internal/mcpserver/golden_v2_ranking_test.go` (remove the expected-failure switch)
- Delete: `testdata/golden/search.json`, `testdata/golden/snippets.json`, `testdata/golden/sanitize.json`, and their tests and loader code. Edit `KNOWN-DIFFS.md` to drop the notes on them.
- [ ] **Step 1: Remove the expected-failure switch** of `TestGoldenV2Ranking` (Task 0).
- [ ] **Step 2: Run** `go test ./internal/mcpserver -run TestGoldenV2Ranking -count=1`. Expected: PASS, or failures that are true port bugs. Fix those in the store or mcpserver code with a unit test first. Report every remaining diff and why it is a real difference, before adding a row.
- [ ] **Step 3: Delete** the TS search, snippet and sanitize goldens and their tests. Then run `go test ./... -count=1`. Expected: PASS.
- [ ] **Step 4: Commit** `test: v2 ranking golden passes; drop TS search, snippet and sanitize goldens`.

### Task 8: Replay harness, benchmarks, docs

**Files:**
- Create: `internal/store/replay_test.go`
- Modify: `README.md` (install notes), `internal/store/storage_bench_test.go` (keep `BenchmarkSearchTrigram`)

**Interfaces:**
- `replay_test.go`: `TestReplay` skips unless `REPLAY_DB` and `REPLAY_IN` are set.
  - It copies `REPLAY_DB` into `t.TempDir()` and opens it, which migrates it.
  - It reads the JSONL that `tools/audit/ctx_search_inputs.py` writes: one line per call, `{"id", "ts", "cwd", "session", "input"}`, where `input` holds `queries` (a list, or a string in a few old calls), `source`, `scope` and `sort`. Timeline calls (`sort: "timeline"`) are skipped and counted.
  - For each query: identity from `config.Resolve(cwd)`; scope `worktree` when the project key exists in the DB, else `project`; `Limit 6`, via `SearchWithFallback`.
  - It writes to `REPLAY_OUT` a JSON summary with:
    - `queries`, `errors`, `zero_hits` and `mean_hits`;
    - `p50_ms` and `p95_ms`;
    - per query, the top-5 `(source label, ord)` list without content.
  - It writes no content and no query text to the log.
  - Base for comparison: the same file runs on the 6a tip, because `SearchWithFallback` and its options exist there. Keep it compiling on both. Base and branch must run on the same DB snapshot file.

- [ ] **Step 1: Write** `TestReplay`, plus a self-test `TestReplaySynthetic`: a temp DB and a 3-line JSONL produce the expected summary counts.
- [ ] **Step 2: Benchmarks.** Run `BenchmarkSearchTrigram`, `BenchmarkSearchCommonPrefix` and `BenchmarkReindexSource` on base and branch at the same load (scratch worktree for base, as in 6a). Also run `python3 -I bench/hook-latency.py bin/cmgo-hook` on both.
- [ ] **Step 3: Docs.** README install notes: after `cmgo install`, restart sessions. Check the skills (`ctx-search`) for text about snippet markers (`…`) or ranking, and update it.
- [ ] **Step 4: Verify:**
  - `gofmt -l .` prints nothing;
  - `go vet ./...`;
  - `go test ./... -count=1`;
  - `go test -race ./... -count=1` (tail, and `grep -c "DATA RACE"` = 0);
  - `go list -deps ./cmd/cmgo-hook | grep -E 'mcpserver|executor|fetch|walk'` prints nothing.
- [ ] **Step 5: Commit** `test: replay harness; docs`.

**Checkpoint C** after Task 8. Report:
- all evidence from Steps 2 and 4;
- the harness command line, for the reviewer to run on the live copy for base and branch;
- the proposed CLAUDE.md text (spec §12) as OLD/NEW pairs, where each OLD occurs once.
