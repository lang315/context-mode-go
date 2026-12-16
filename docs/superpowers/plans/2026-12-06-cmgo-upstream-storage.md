# cmgo upstream sync PR 6a: FTS storage Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Stop full FTS table scans for per-source deletes, `ord` and trigram hit mapping, keep the FTS index compact, and make `ctx_execute` previews and `ctx_batch` sections show their own output.

**Architecture:** Migration 9 adds `sources.first_chunk` and rebuilds `chunks_trigram` so a chunk has one rowid in both FTS tables. A source's chunks are a contiguous rowid range, so deletes and `ord` use the range, and a trigram hit is its own chunk. Cleanup runs FTS `optimize` daily, `cmgo install` runs one `VACUUM`, and execute/batch output is chunked at 1024 B.

**Tech Stack:** Go 1.27, ncruces go-sqlite3 (SQLite 3.53.4, FTS5), `go test` benchmarks.

**Spec:** `docs/superpowers/specs/2026-12-06-cmgo-upstream-storage-design.md` (read §2-§8 first). Facts: `docs/superpowers/research/2026-12-04-upstream-v2/pr6-facts-cmgo.md` §4-§8.

The owner approved this plan and decisions Q126-Q128 on 2026-12-06.

## Global Constraints

- Branch `upstream-v2-storage`, base `546283a` (PR 5 tip). Do not push.
- Migration 9 is appended to `migrations` in `internal/store/store.go` with the exact SQL of spec §2.2. Never edit an existing entry. `LatestSchema()` becomes 9.
- Invariants (spec §2.1): a source's chunks are rowids `first_chunk .. first_chunk + chunk_count - 1`; a chunk has the same rowid and `source_id` in `chunks` and `chunks_trigram`; `first_chunk` is NULL when unknown or the source has no chunks.
- A range delete always also tests `source_id = ?` (spec §2.3).
- No reply text changes. Goldens pass unchanged, except chunk-count values for execute/batch output, recorded as `chunks:output-1024` in `V2-KNOWN-DIFFS.md` only if a case changes (Q124).
- `store.OutputChunkBytes = 1024` for `ctx_execute` and `ctx_batch` output only. `store.ChunkMaxBytes` stays 4096.
- `cmd/cmgo-hook` must not import `mcpserver`, `executor`, `fetch` or `walk`.
- cmgo is installed live: run binaries only with `CMGO_DIR`, `HOME` and `CLAUDE_CONFIG_DIR` in scratch. No `go install`, `cmgo install` on the real home, npm, node or `claude`.
- Never read or touch `~/.claude/cmgo`. The reviewer runs every measurement on a copy of the live DB (Task 6 Step 4).
- Commits in English, ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Import grouping: stdlib, blank line, module imports.
- Do not edit CLAUDE.md: send the proposed text at checkpoint C (Q125).

## Review Focus

1. Rows written by a PR 5 `serve` after migration 9 (NULL `first_chunk`, automatic rowids in both tables): delete, `ord`, ordered read and search must all still be right. Test: `TestOldWriterRowsAfterMigration9` (Task 2).
2. A source with 0 chunks (`chunk_count` 0, `first_chunk` NULL) next to sources with chunks: deleting it removes no chunk of another source. Test: `TestDeleteEmptySource` (Task 2).
3. A non-contiguous source (left NULL by the migration): every reader and deleter takes the slow path and gives the same result as before. Test: `TestNonContiguousSourceSlowPath` (Task 2).
4. A trigram row whose rowid belongs to another source in `chunks`: the hit is dropped, never shown as the other chunk (Q123). Test: `TestTrigramMismatchDropped` (Task 2).
5. `VACUUM` while another connection holds a read transaction or the write lock: it fails with `database is locked` after the busy timeout (measured); install must open with a 2 s busy timeout, print the skipped line within about 2 s, and exit 0. Tests: `TestCompactBusy`, `TestInstallCompacts` (Task 4).

---

### Task 1: Migration 9 and writers

**Files:**
- Modify: `internal/store/store.go` (append migration 9)
- Modify: `internal/store/index.go:155-190` (`insertSource`), `internal/store/index.go:47-52` (`Source` gets `FirstChunk`)
- Test: `internal/store/storage_test.go` (new)

**Interfaces:**
- Produces: column `sources.first_chunk INTEGER NULL`; `Source.FirstChunk sql.NullInt64` (filled wherever `Source` rows are read); `LatestSchema() == 9`.

- [ ] **Step 1: Write the failing tests** in `internal/store/storage_test.go`:
  - `TestMigration9`: `openAtVersion(t, path, 8, seed...)` with chunks inserted by raw SQL for 3 sources: A with 3 contiguous chunks, B with 2 contiguous chunks, C with 2 chunks whose rowids are not contiguous (insert A1, C1, A2..., or give explicit rowids 10, 12 for C). Seed `chunks_trigram` with automatic rowids in a different order so trigram rowids differ from chunk rowids. Assert after `Open`: `user_version` 9 and `LatestSchema() == 9`; `first_chunk` = min rowid for A and B and NULL for C; `SELECT count(*) FROM chunks c JOIN chunks_trigram t ON t.rowid = c.rowid AND t.source_id = c.source_id` equals the chunk count (7); a trigram `MATCH` for a word of C's second chunk returns C's rowid for that chunk.
  - `TestInsertSetsFirstChunk`: `Index` two sources (3 and 2 chunks), `IndexBashOutput` one. For each: `first_chunk` = `SELECT min(rowid) FROM chunks WHERE source_id = id`, `max - min + 1 == chunk_count`, and the JOIN above matches every chunk. A source indexed with 0 chunks has NULL `first_chunk`.
- [ ] **Step 2: Run** `go test ./internal/store -run 'TestMigration9|TestInsertSetsFirstChunk' -count=1`. Expected: FAIL (no column / user_version 8).
- [ ] **Step 3: Implement.** Append migration 9 (spec §2.2, verbatim). In `insertSource`: insert all chunks into `chunks` first, collecting each `LastInsertId`; insert into `chunks_trigram` with `(rowid, title, content, source_id, content_type)` using those rowids; then `UPDATE sources SET first_chunk = ? WHERE id = ?` with the first rowid (skip when no chunks). Read `first_chunk` into `Source.FirstChunk` wherever a `Source` is scanned (`SourceByLabel` and friends).
- [ ] **Step 4: Run** the two tests, then `go test ./internal/store -count=1`. Expected: PASS. Migration tests for 4, 5, 8 still assert their own version: update only the `want` user_version numbers that compare against `LatestSchema()`, not the version they seed.
- [ ] **Step 5: Commit** `feat(store): migration 9: first_chunk ranges and a shared trigram rowid`.

### Task 2: Range deletes and readers

**Files:**
- Create: `internal/store/chunkrange.go`
- Modify: `internal/store/index.go:18-30` (`replaceSource`), `:244` (`SourceChunks`); `store.go:364-370` (cleanup deletes); `purge.go:42-46, 88-94`; `remap.go:155-163` (`deleteSource`); `search.go:155-200` (trigram mapping, select `first_chunk`); `fallback.go:66-74` (`withOrd`); `sources.go:145-146, 163`; `terms.go:26`; `timeline.go:55`
- Test: `internal/store/storage_test.go`

**Interfaces:**
- Consumes: `sources.first_chunk` (Task 1).
- Produces:
  - `func deleteSourceChunks(tx *sql.Tx, where string, args ...any) (int64, error)`: for every `sources` row matching the SQL predicate `where` (over `sources` columns, args bound in order, numbered params allowed), delete its chunks from both FTS tables. With `first_chunk` set: `DELETE FROM <t> WHERE rowid BETWEEN ? AND ? AND source_id = ?`. With NULL: `DELETE FROM <t> WHERE source_id = ?`. Returns the number of `chunks` rows deleted. It does not delete the `sources` rows; callers keep their own `DELETE FROM sources`.
  - `func chunkFilter(first sql.NullInt64, count int, sourceID int64) (string, []any)`: the `WHERE` fragment (without `WHERE`) selecting one source's chunks: `rowid BETWEEN ? AND ? AND source_id = ?` or `source_id = ?`. Used by every in-order reader.
  - `SearchResult` gains an unexported `firstChunk sql.NullInt64`, filled from `sources.first_chunk` in `ftsSearch`.

- [ ] **Step 1: Write the failing tests:**
  - `TestRangeDeleteOneSource`: 3 sources indexed; `replaceSource` (via re-`Index` of the middle label), `PurgeSource`, `PurgeProject` (other project untouched), cleanup of an old source, and `RemapProjects` dropping a duplicate each leave exactly the other sources' chunks in both tables (count per `source_id`).
  - `TestDeleteEmptySource` (Review Focus 2): sources E (0 chunks) between X and Y; purge E; X and Y keep all chunks.
  - `TestNonContiguousSourceSlowPath` (Review Focus 3): a v8 seed with a non-contiguous source C, migrated; `SourceChunks(C)`, `SourceText(C)`, `SourceCard(C)`, search hits on C (with `Ord`), and `PurgeSource(C)` give the same results as a contiguous copy of C's content.
  - `TestOldWriterRowsAfterMigration9` (Review Focus 1): after migration, insert a source the way PR 5 did (raw SQL: `sources` row without `first_chunk`, chunks into `chunks` then into `chunks_trigram` with automatic rowids), then a new-style `Index`, then a second old-style source. After each insert, the rowid-and-`source_id` join count of the two tables equals the chunk count. A search finds the old sources' chunks with the right `Ord`, and `PurgeSource` on each removes exactly its chunks.
  - `TestTrigramMismatchDropped` (Review Focus 4): index sources A and B. With raw SQL insert a `chunks` row at rowid R (unused, e.g. max+100) with `source_id` = A and content `qqzzmark`, and a `chunks_trigram` row at the same rowid R with `source_id` = B and content `qqzzmark`. Call the trigram search directly (`ftsSearch` on table `chunks_trigram`, same package): no result has `ChunkID` R. The porter search still returns R for A (that pair is valid).
  - `TestOrdFromRange`: for every hit of a pooled search over 3 sources, `Ord` equals `SELECT count(*) FROM chunks WHERE source_id = ? AND rowid < ?`.
- [ ] **Step 2: Run** `go test ./internal/store -run 'TestRangeDelete|TestDeleteEmpty|TestNonContiguous|TestOldWriter|TestTrigramMismatch|TestOrdFromRange' -count=1`. Expected: FAIL (`deleteSourceChunks` undefined; mismatch test returns the wrong hit).
- [ ] **Step 3: Implement.**
  - Every chunk delete listed in **Files** calls `deleteSourceChunks` with the predicate it uses today (e.g. cleanup's `stale` with `?1`, `?2`; `PurgeSource` returns its chunk count from it).
  - `replaceSource`: when no source matches, return without touching the FTS tables.
  - `ftsSearch`: select `sources.first_chunk`. For `chunks_trigram`, join `chunks` on `chunks.rowid = chunks_trigram.rowid` and require `chunks.source_id = chunks_trigram.source_id`; delete the per-row mapping loop (search.go:187-199). Check with `EXPLAIN QUERY PLAN` in a test log that the join is a rowid lookup, not a scan.
  - `withOrd`: `Ord = ChunkID - firstChunk` when valid, else today's count.
  - In-order readers use `chunkFilter` (read `first_chunk`, `chunk_count` from `sources` by id first).
- [ ] **Step 4: Run** the tests above, then `go test ./internal/store ./internal/mcpserver ./internal/hookcmd -count=1`. Expected: PASS, goldens unchanged.
- [ ] **Step 5: Commit** `feat(store): delete and read a source's chunks by rowid range`.

**Checkpoint A** after Task 2: diff stat, test output (red then green for each test), `go vet ./...`, `go test ./... -count=1`.

### Task 3: Backfill at serve start and daily optimize

**Files:**
- Create or modify: `internal/store/chunkrange.go` (`BackfillFirstChunk`)
- Modify: `internal/store/store.go` (`CleanupIfDue`), `cmd/cmgo/serve.go:72-74`
- Test: `internal/store/storage_test.go`, `cmd/cmgo/serve_test.go` if a serve-start test exists, else store only

**Interfaces:**
- Produces: `func (s *Store) BackfillFirstChunk() (int64, error)`: when `EXISTS (SELECT 1 FROM sources WHERE first_chunk IS NULL AND chunk_count > 0)`, runs the migration's `UPDATE ... FROM` restricted to `sources.first_chunk IS NULL`; returns rows updated. Without such rows it writes nothing (no write transaction).

- [ ] **Step 1: Write the failing tests:**
  - `TestBackfillFirstChunk`: after migration, add a PR 5-style source (as in `TestOldWriterRowsAfterMigration9`); `BackfillFirstChunk()` returns 1 and sets its `first_chunk` to its min rowid; a second call returns 0. A non-contiguous source stays NULL.
  - `TestCleanupOptimizes`: build two identical DBs with 50 indexed sources and set `indexed_at` of 40 of them past retention. In DB 1 delete those 40 with `PurgeSource` (no optimize). In DB 2 run `CleanupIfDue`. Assert DB 2 has fewer `chunks_trigram_data` rows and fewer `chunks_data` rows than DB 1, and both have the same 10 sources.
- [ ] **Step 2: Run** them. Expected: FAIL.
- [ ] **Step 3: Implement.** `CleanupIfDue`, after its commit, runs the two `optimize` statements of spec §3 (errors ignored, like `index.go:145-146`). `serve.go` calls `st.BackfillFirstChunk()` right after `CleanupIfDue`, every start; an error prints `cmgo: first_chunk backfill skipped: <err>` to stderr and is never fatal.
- [ ] **Step 4: Run** the tests and `go test ./internal/store ./cmd/... -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): backfill first_chunk at serve start; optimize FTS in daily cleanup`.

### Task 4: One VACUUM at install

**Files:**
- Create: `internal/store/compact.go`
- Modify: `cmd/cmgo/install.go` (after `remapKeys`)
- Test: `internal/store/compact_test.go`, `cmd/cmgo/install_test.go`

**Interfaces:**
- Produces: `func (s *Store) Compact(minFree float64) (vacuumed bool, err error)`: reads `PRAGMA freelist_count` and `PRAGMA page_count`; when `freelist < minFree * page_count` returns `false, nil`; else `VACUUM`, then `PRAGMA wal_checkpoint(TRUNCATE)` (its busy result is ignored: the WAL then shrinks at a later checkpoint).
- `cmd/cmgo/install.go`: `func compactDB(stdout io.Writer) error` runs after `remapKeys` when the DB exists, opens the store with `store.OpenWith(cfg.DBPath, store.Options{BusyTimeout: 2 * time.Second})`, calls `Compact(0.25)`, measures `cmgo.db` + `cmgo.db-wal` sizes before and after, and prints exactly one of:
  - `cmgo: compacted <path>: <before> MB -> <after> MB` (one decimal; sizes are `cmgo.db` plus `cmgo.db-wal`);
  - `cmgo: compaction skipped (<err>); run cmgo install again after closing Claude Code sessions`;
  - nothing, when not sparse.
  It always returns nil (install succeeds).

- [ ] **Step 1: Write the failing tests.** A sparse DB for these tests: index 200 sources of about 4 KB each, `PurgeSource` 150 of them, then run both FTS `optimize` statements (FTS5 deletes alone free almost no pages), checkpoint, and assert the precondition `freelist_count * 4 >= page_count` before calling `Compact`.
  - `TestCompactSparse`: `Compact(0.25)` returns true; `cmgo.db` is smaller than before and `cmgo.db-wal` is 0 bytes.
  - `TestCompactDense`: a fresh DB with a few sources: `Compact(0.25)` returns false, nil, and the file is unchanged.
  - `TestCompactBusy` (Review Focus 5): on a sparse DB opened with `OpenWith(path, Options{BusyTimeout: 500 * time.Millisecond})`, two cases: a second connection holds a write transaction, and a second connection holds an open read transaction (`BEGIN`, a `SELECT`, no commit). Each time `Compact` returns an error containing `locked` in under 2 s, and the DB still opens and searches afterwards.
  - `TestCompactKeepsRowids`: on a sparse DB, the `(source_id, rowid)` list of `chunks` and the trigram join count are identical before and after `Compact`.
  - `cmd/cmgo` `TestInstallCompacts`: scratch `HOME`, `CLAUDE_CONFIG_DIR`, `CMGO_DIR` with a sparse DB; `cmgo install` (as the existing install tests run it) prints a line matching `^cmgo: compacted .*: [0-9.]+ MB -> [0-9.]+ MB` and exits 0. With a second connection holding a read transaction it prints the skipped line, exits 0, and returns in under 5 s.
- [ ] **Step 2: Run** `go test ./internal/store -run TestCompact -count=1` and `go test ./cmd/cmgo -run TestInstallCompacts -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement** `Compact` and `compactDB` as above.
- [ ] **Step 4: Run** the tests. Expected: PASS.
- [ ] **Step 5: Commit** `feat(install): vacuum a sparse database once`.

### Task 5: 1024 B chunks for execute and batch output

**Files:**
- Modify: `internal/store/chunk_spans.go` (add `OutputChunkBytes`), `internal/mcpserver/execute.go:186`, `internal/mcpserver/batch.go:78`
- Test: `internal/mcpserver/execute_test.go`, `internal/mcpserver/batch_test.go`; `testdata/golden/V2-KNOWN-DIFFS.md` only if a golden changes

**Interfaces:**
- Produces: `const OutputChunkBytes = 1024` in package `store`.

- [ ] **Step 1: Write the failing tests:**
  - `TestExecutePreviewShowsChunks`: `ctx_execute` with shell code printing 50 KB of short distinct lines (e.g. `seq` with a prefix) and an intent naming 3 lines that sit far apart. The reply has the head line, contains each of the 3 named lines, and ends with the `ctx_search(...)` more line. On base it shows none of them (each 4096 B span is over budget).
  - `TestBatchFiveQueriesShowOwnOutput`: `ctx_batch` with one command printing about 20 KB with 5 distinct marker words spread through it, and 5 queries, one per marker. Every section contains its marker line from the batch's own output; no section is `No new section.`.
- [ ] **Step 2: Run** them. Expected: FAIL.
- [ ] **Step 3: Implement**: the two call sites use `store.ChunkSpans(text, store.OutputChunkBytes)`.
- [ ] **Step 4: Run** `go test ./internal/mcpserver -count=1`. Expected: PASS. If a golden case changes only because of the chunk count of execute/batch output, add the `chunks:output-1024` row to `V2-KNOWN-DIFFS.md` with the case ids, and list them at checkpoint B. Any other golden change is a bug.
- [ ] **Step 5: Commit** `feat(mcpserver): chunk execute and batch output at 1024 B`.

**Checkpoint B** after Task 5: diff stat since A, test output, the rendered replies of the two Task 5 tests (trimmed to the first 20 lines each), `go test ./... -count=1`.

### Task 6: Benchmarks, measurements, docs

**Files:**
- Create: `internal/store/storage_bench_test.go`
- Modify: `README.md` (install section: restart sessions; the compaction line), `skills/` only if a skill states chunk sizes (grep first)
- Evidence only: no repo file for the live-copy numbers

**Interfaces:**
- Consumes: only APIs that exist on base `546283a` too (`Open`, `Index`, `SearchWithFallback`, `SearchOpts`), so the same file runs on base.

- [ ] **Step 1: Write** `BenchmarkSearchTrigram` with sub-benchmarks `200x100` and `2x10000`: 20k chunks of distinct generated text (not one repeated line), a pooled search (`Scope: "project"`) for a 3-word query that matches about 1% of chunks, reported per op. Write `BenchmarkReindexSource`: a 20k-chunk DB, re-`Index` one existing label of 100 chunks per op.
- [ ] **Step 2: Run on base and on the branch** at the same load. Base: `git worktree add <scratch>/base 546283a`, copy the bench file in, `go test ./internal/store -run '^$' -bench 'SearchTrigram|ReindexSource' -benchtime 20x -count 3`, then remove the worktree. Branch: the same command. Record `uptime` before each.
- [ ] **Step 3: Hook benches.** `go build -o bin/ ./cmd/cmgo ./cmd/cmgo-hook && python3 -I bench/hook-latency.py bin/cmgo-hook` on the branch and on a base build, same load. Report every line; `posttooluse bash compact (20 KB)` must not be slower than base beyond noise (state both p95). Also `go test ./internal/hookcmd -run '^$' -bench BenchmarkHookPersisted1MiB -benchtime 10x -count 3` on base and branch at the same load: the branch must not be slower beyond noise (PR 4's 1 MiB cap was gated on this path, which Task 1 changes).
- [ ] **Step 4: Live copy: not done by the implementer.** The reviewer runs the branch `bin/cmgo install` and `cmgo doctor` on a copy of the live DB at checkpoint C and reports migration time, the compaction line, sizes and `integrity_check`.
- [ ] **Step 5: Docs.** README install section: after `cmgo install`, restart every Claude Code session; mention the one-time compaction line. Check skills for chunk-size text.
- [ ] **Step 6: Verify** `gofmt -l .` (nothing), `go vet ./...`, `go test ./... -count=1`, `go test -race ./... -count=1` (tail, `grep -c "DATA RACE"` = 0), `go list -deps ./cmd/cmgo-hook | grep -E 'mcpserver|executor|fetch|walk'` (nothing).
- [ ] **Step 7: Commit** `docs: storage changes; storage benchmarks`.

**Checkpoint C** after Task 6: all evidence from Steps 2, 3, 5 and 6, and the proposed CLAUDE.md text (Store paragraph: `sources.first_chunk` and the two invariants, daily `optimize`, install `VACUUM`, 1024 B output chunks), each as OLD/NEW pairs where OLD occurs once.
