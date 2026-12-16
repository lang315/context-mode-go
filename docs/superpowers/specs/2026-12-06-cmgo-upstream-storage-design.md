# cmgo upstream sync PR 6a: FTS storage, chunk size for execute and batch

Date: 2026-12-06. Branch `upstream-v2-storage`, stacked on `upstream-v2-stats` (PR 5, #26). Decisions Q105-Q120 (§9). Facts: `docs/superpowers/research/2026-12-04-upstream-v2/pr6-facts-{upstream,cmgo,live}.md`.

PR 6 is split (Q105). 6a, this spec, changes storage and two chunk sizes and leaves ranking alone. 6b ports v2's ranking, snippets and reply shaping, and gets its own spec.

## 1. Goals

- Searching the trigram table no longer maps each hit to a chunk with two full-table scans. Today this costs about 120 ms at 20k chunks in 200 sources, and 1.19 s at 20k chunks in 2 sources (facts-cmgo §7).
- Deleting a source's chunks (re-index, Bash compaction, cleanup, purge, remap) and finding a hit's `ord` no longer scan whole FTS tables.
- The FTS index stops growing with deleted data. On a copy of the live DB, 3 MB of chunk text took 62 MB of trigram index and 10 MB of porter index; after an `optimize` they were 8.9 MB and 1.3 MB. Through the Go store in WAL mode, with a second connection open: migration 9 took 0.73 s, `VACUUM` 0.27 s, and after `wal_checkpoint(TRUNCATE)` the file was 45.5 MB with an empty WAL (from 122 MB). Before the checkpoint the WAL held 45.8 MB.
- Why it grew: the existing `optimize` runs after every 50 `Index` calls of one process (store/index.go:55, 142). A `serve` process rarely reaches 50, and Bash compaction never counts, so in practice it never ran.
- A `ctx_execute` preview and a `ctx_batch` section can show their own output again (§5).

Non-goals: ranking, snippets, reply text (6b). The chunkers themselves (Q108). `session_events` size.

## 2. Storage: rowid ranges (Q111, Q116)

### 2.1 Invariants

1. A source's chunks have contiguous rowids in `chunks`: `first_chunk .. first_chunk + chunk_count - 1`. `insertSource` is the only writer of chunks (callers: `Index`, `IndexBashOutput`, `import`), it writes all of a source's chunks in one transaction, and nothing appends to an existing source. Checked on the live DB: 136 of 136 sources.
2. A chunk has the same rowid and `source_id` in `chunks` and `chunks_trigram` (live DB: 2,216 of 2,216 chunks already do).
3. `sources.first_chunk` is the rowid of the source's first chunk, or NULL when unknown (a row written by an older binary, or a source whose chunks are not contiguous). A source with no chunks has NULL.

### 2.2 Migration 9

Appended to `migrations`, SQL only:

```sql
ALTER TABLE sources ADD COLUMN first_chunk INTEGER;
UPDATE sources SET first_chunk = r.a
FROM (SELECT source_id, min(rowid) AS a, max(rowid) AS b, count(*) AS n FROM chunks GROUP BY source_id) AS r
WHERE r.source_id = sources.id AND r.b - r.a + 1 = r.n AND r.n = sources.chunk_count;
CREATE VIRTUAL TABLE chunks_trigram_v9 USING fts5(
  title, content, source_id UNINDEXED, content_type UNINDEXED,
  tokenize = 'trigram');
INSERT INTO chunks_trigram_v9 (rowid, title, content, source_id, content_type)
  SELECT rowid, title, content, source_id, content_type FROM chunks;
DROP TABLE chunks_trigram;
ALTER TABLE chunks_trigram_v9 RENAME TO chunks_trigram;
INSERT INTO chunks (chunks) VALUES ('optimize');
```

- `first_chunk` is set only where invariant 1 holds, so a range never covers another source's rows.
- The trigram table is rebuilt from `chunks`, which makes invariant 2 true on any DB and also compacts it.
- The rebuild and the `optimize` took 0.74 s and about 0.5 s with the `sqlite3` CLI on the live copy. In cmgo (wasm) expect up to 2-3 times that. The first store open runs it; in the normal flow that is `cmgo install` (§4). If a hook opens first, other hooks may wait up to their 2 s busy timeout and drop events once (Q119).

### 2.3 Writers

- `insertSource` inserts each chunk into `chunks`, then into `chunks_trigram` with `rowid` set to the `chunks` rowid. It sets `sources.first_chunk` to the first chunk's rowid (NULL when there are no chunks).
- Every delete of a source's chunks goes through one helper. For a source with `first_chunk`, it deletes `WHERE rowid BETWEEN first_chunk AND first_chunk + chunk_count - 1 AND source_id = ?` in both tables. FTS5 plans this as a rowid range (`EXPLAIN QUERY PLAN`: `SCAN chunks_trigram VIRTUAL TABLE INDEX 0:><`), where `WHERE source_id = ?` is a full scan (`INDEX 0:`). The `source_id` test keeps the delete safe if a range were wrong. For a source with NULL `first_chunk` it uses today's `WHERE source_id = ?` scan. Callers: `replaceSource`, `CleanupIfDue`, `PurgeProject`, `PurgeSource`, `RemapProjects` (store/index.go:21-22, store.go:364-367, purge.go:42-45 and 88-92, remap.go:157).
- `replaceSource` looks up the ids first and does nothing to the FTS tables when there are none, which is the case for every Bash compaction (its label carries the tool use id).

### 2.4 Readers

- `ord` of a hit is `rowid - first_chunk` when `first_chunk` is set, else today's count query (store/fallback.go:69).
- A trigram hit's chunk rowid is its own rowid. The search joins `chunks` on rowid and on `source_id` and drops a row that does not match, so a broken invariant 2 loses that hit instead of returning the wrong chunk (replaces store/search.go:187-199).
- Other reads that list a source's chunks in order (`sources.go:163`, `terms.go:26`, `index.go:244`, `timeline.go:55`) use the rowid range when it is set.

### 2.5 Older binaries

A `cmgo serve` of PR 5 or older keeps running until its session restarts. It opens a v9 DB without migrating (`migrate` returns when `user_version >= len(migrations)`), writes sources with NULL `first_chunk`, and inserts both FTS tables with automatic rowids. Both tables have the same highest rowid after the migration and are always written together, so the automatic rowids stay equal (invariant 2), as the live DB shows.

The new `serve`, at start, fills NULL `first_chunk` the same way as the migration (contiguous sources only). It runs in the same place as the cleanup, every start, and is cheap when nothing is NULL. Readers use the slow path until then (§2.3, §2.4).

Recorded after the build: `BackfillFirstChunk` keeps a watermark in the `meta` key `first_chunk_backfill_id`, the highest source id it has examined, and looks only at sources above it, so a source that can never be filled (not contiguous, no chunks) is not re-examined at every start. It is safe because `sources.id` is `AUTOINCREMENT`: an id is never reused, so a later source from an older `serve` always has a higher id than the watermark.

Install text and the PR say: restart every Claude Code session after `cmgo install`.

## 3. Daily FTS optimize (Q117)

`CleanupIfDue` (at most once per 24 h, at `serve` start) runs, after its deletes:

```sql
INSERT INTO chunks (chunks) VALUES ('optimize');
INSERT INTO chunks_trigram (chunks_trigram) VALUES ('optimize');
```

On the live copy, after deleting 70% of the chunks, both took 0.09 s together, and on an index that was already compact, under 0.01 s. The existing every-50-calls `optimize` stays. FTS5 `secure-delete` is not used: deleting the same chunks took 2.1 s instead of 0.22 s and the index did not shrink.

## 4. One VACUUM at install (Q118)

`cmgo install`, after it opens the store (which runs migration 9) and after the key remap, runs `VACUUM` once when the free pages are at least a quarter of the file (`PRAGMA freelist_count` against `PRAGMA page_count`).

- `VACUUM` writes the whole new file into the WAL, so it is followed by `PRAGMA wal_checkpoint(TRUNCATE)`. Sizes count `cmgo.db` plus `cmgo.db-wal`.
- The store for this step is opened with `store.OpenWith(path, Options{BusyTimeout: 2 * time.Second})`. Measured: `VACUUM` fails with `database is locked` after the busy timeout while another connection holds the write lock; the default 30 s would stall install. A plain read transaction does not block `VACUUM`; it makes the following `wal_checkpoint(TRUNCATE)` busy, so the WAL keeps the new image until a later checkpoint (an earlier probe that said otherwise used `store.Begin`, which takes the write lock). Idle `serve` processes hold no transaction, so `VACUUM` normally succeeds with sessions open. `VACUUM` keeps FTS rowids (measured), so the invariants of §2.1 hold.
- On success it prints `cmgo: compacted <path>: <before> -> <after>` with sizes in MB (`cmgo.db` plus `cmgo.db-wal`). When the checkpoint reports busy (a session holds a read transaction), install tries the checkpoint once more after 500 ms; if it is still busy, `<after>` is the size of `cmgo.db` alone and the line ends with ` (WAL shrinks at the next checkpoint)` (Q129).
- On any error, for example a busy DB while sessions are open, it prints `cmgo: compaction skipped (<error>); run cmgo install again after closing Claude Code sessions` and install still succeeds.
- No periodic `VACUUM`: it rewrites the whole file each time.

## 5. Chunk size for ctx_execute and ctx_batch output (Q109)

`ChunkSpans` fills each chunk with whole lines up to its size, so with 4096 almost every chunk of a long output is close to 4096 B. Two budgets are smaller than that:

- The `ctx_execute` preview of an output that does not fit has `4096 - head - 2 - more` bytes, which is always under 4096. A full chunk never fits, so the preview shows little or nothing beyond the tail (facts-cmgo §6).
- A `ctx_batch` query's share is `(16384 - fixed) / n`. From 4 queries up it is under 4096, so the batch's own chunks are skipped and the section says `No new section.` (facts-cmgo §5).

The output of `ctx_execute` (execute.go:186) and of each `ctx_batch` command block (batch.go:78) is chunked with `ChunkSpans(text, 1024)`. A new constant `store.OutputChunkBytes = 1024` names it (Q121). Chunks fill close to their size, so the preview budget (about 3,800-4,000 B) holds up to 3 chunks, and a batch shows its own chunks up to 15 queries (share `(16384 - fixed)/n` >= 1024). With 2048 it would be 1 chunk and 7 queries. `ctx_index` `path`/`content`, Markdown, plain text and JSON chunking keep 4096. The in-order read is unchanged: spans still concatenate to the text.

Recorded after the build: a line longer than a chunk is cut across chunks. `ctx_batch` tracks, per chunk, how many bytes belong to its block's head and whether it is the last chunk of its block (`blockEnd`); a chunk that does not end in a newline and is not a block's last chunk is a cut span. `joinSpans` (`internal/mcpserver/spans.go`) glues a cut span to the span with the next rowid when both are shown, so the line comes back whole; all other spans are joined with a newline. The reply text changes only for lines longer than a chunk (1024 B); shorter lines come out as before.

## 6. Closed without a change: batch share overflow (Q110)

What is not counted against a query's share is the `## <q>` head (at most 260 B) and the `No hits.` / `No new section.` lines. They overflow the share only when the heads alone exceed it, which takes more than about 60 queries in one call. `reply()` caps the text at 16384 B anyway. No change.

## 7. Tests and evidence (Q120)

- Store:
  - Migration 9 on a v8 file with contiguous and non-contiguous sources: `first_chunk` is set only for the contiguous ones; every chunk has the same rowid and `source_id` in both tables; FTS search returns the same chunks before and after.
  - Writes set `first_chunk`, and trigram rowids equal chunk rowids.
  - Range deletes remove exactly one source's chunks, including the NULL slow path.
  - `ord` from the range equals the count query.
  - A broken pair (a trigram row whose rowid has another `source_id` in `chunks`) is dropped from results.
  - Cleanup runs `optimize` (the FTS `_data` page count drops after deletes).
  - The serve-start backfill fills a NULL `first_chunk` left by an older-style write.
- mcpserver:
  - A `ctx_execute` output of 50 KB with an intent previews whole chunks that match it.
  - A `ctx_batch` with 5 queries shows its own output in each section that has a hit.
- install: VACUUM runs when the free list is large and prints the sizes; a held write lock gives the skipped line and exit 0.
- Benchmark `BenchmarkSearchTrigram` in `internal/store`: 20k chunks as 200 sources × 100 chunks and as 2 sources × 10,000 chunks, pooled search. Numbers before (run on the base commit) and after go in the PR.
- Benchmark `BenchmarkReindexSource` in `internal/store`: re-index an existing label (so `replaceSource` deletes its chunks) in a DB of 20k chunks, before and after. The Bash compaction bench does not cover this: its labels are new, so nothing is deleted.
- `bench/hook-latency.py`: `posttooluse bash compact (20 KB)` is not slower than on base, measured at the same load.
- DB size on a copy of the live DB: after migration 9 and `optimize`, and after `VACUUM`.
- The usual evidence: gofmt, vet, `go test`, the `-race` tail, `go list -deps ./cmd/cmgo-hook` clean.

## 8. Parity and docs

- No reply text changes in 6a. The goldens must pass unchanged, except values that depend on chunk counts for `ctx_execute`/`ctx_batch` output. If any such case changes, the plan lists it and the change is recorded in `V2-KNOWN-DIFFS.md` as `chunks:output-1024` (Q124).
- CLAUDE.md (edited by the reviewer, Q125): the Store paragraph names `sources.first_chunk` and the two invariants, the daily `optimize`, the install `VACUUM`, and the 1024 B output chunks.

## 9. Decisions

- **Q105.** Split PR 6 into 6a (storage, chunk size) and 6b (v2 ranking, snippets, reply shaping); 6a first.
- **Q106.** T8 (JSON array rows) not ported: no JSON array source in the live DB.
- **Q107.** Lost bet not ported: its only effect is in v2's output-replace hook, which cmgo does not have.
- **Q108.** cmgo's chunkers stay; v2's chunker is not ported.
- **Q109, Q121.** `ctx_execute` and `ctx_batch` output is chunked at 1024 B (Q109 said 2048; its arithmetic was wrong).
- **Q110.** Batch share overflow closed without a change.
- **Q111, Q116.** Rowid ranges on `sources.first_chunk` and a shared trigram rowid, instead of a `chunk_rows` table.
- **Q112-Q115.** 6b: v2 ranking with a replay gate, v2 snippets, v2 reply shaping, v2 goldens.
- **Q117.** Daily FTS `optimize` in cleanup; no `secure-delete`.
- **Q118.** One best-effort `VACUUM` in `cmgo install`.
- **Q119.** Migration 9 runs at the first open; older `serve` processes are tolerated until restart.
- **Q120.** Acceptance as in §7.
- **Q122, Q126.** `VACUUM` at install only when free pages are at least 25% of the file, then `wal_checkpoint(TRUNCATE)`. Install opens with a 2 s busy timeout and prints the skipped line when `VACUUM` fails; only a held write lock makes it fail (§4). A read transaction makes the checkpoint busy instead.
- **Q123.** A trigram hit whose rowid does not match a chunk of the same source is dropped.
- **Q124.** Known-diff id `chunks:output-1024`, only if a golden changes.
- **Q125.** CLAUDE.md edit by the reviewer at the end.
- **Q127.** `serve` fills NULL `first_chunk` at every start; one read query when nothing is missing.
- **Q128.** `BenchmarkReindexSource` covers `replaceSource` deleting an existing source.
- **Q129.** A busy checkpoint after `VACUUM`: one retry after 500 ms, then the line shows `cmgo.db` alone with ` (WAL shrinks at the next checkpoint)`.
- **Q130.** PR 6a opens after the Q129 change, on base `upstream-v2-stats`; it is installed only after the PR 4 measurement week.
