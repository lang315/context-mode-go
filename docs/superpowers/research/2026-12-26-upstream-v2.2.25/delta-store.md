# Upstream delta v2.2.20 -> origin/main: store, search, index, fetch

Upstream: `upstream/context-mode` at origin/main (afcc2c78). cmgo: 8a5b571. `U:<path>:<line>` is at origin/main, `C:<path>:<line>` is cmgo.

Repro tests are in a throwaway clone, `/private/tmp/claude-501/s/784100218517/scratchpad/store/repo/` (`internal/store/repro_S{1..5}_test.go`, `internal/fetch/repro_S{6,7,8}_test.go`). Each was run with `go test ./internal/<pkg> -run TestReproS<n> -count=1 -v` and failed as quoted.

## 1. Affected

Ordered by severity.

| ID | Upstream | What goes wrong in cmgo | Evidence | Fix sketch, size | Severity | Golden / hook latency |
|---|---|---|---|---|---|---|
| S1 | 6bb4810c, v2.2.21 (U:src/core/tools/purge.ts:57) | `ctx_purge({session})` deletes only `session_events` and `session_meta`. The sources and chunks that session indexed stay, and `ctx_search` still returns them. C:internal/store/purge.go:9-31; its comment "chunks carry no session id here" is stale since `sources.session_id` exists. | Repro S1: `after PurgeSession (rows=0) search still returns 1 hit(s): "secret zebrafish token\n"` | In the same tx: `deleteSourceChunks(tx, "project = ? AND session_id = ?")`, then delete those `sources` rows (`source_text` goes by trigger). Update the reply count, the comment and `skills/ctx-purge/SKILL.md`. S. | data not deleted (conflicts with the documented scope, see section 4) | none in committed goldens seen failing; not checked whether `v2-search.json` purge cases cover the session scope / no hook path |
| S2 | 94580c39, v2.2.23 (U:src/core/index/chunk.ts:341) | A line longer than the chunk cap with no space near the cut (minified JSON, base64, long ids) is cut mid-token. A search for that whole token finds nothing. `ctx_execute`/`ctx_batch` output is cut every 1024 B, so cmgo cuts four times as often as upstream. C:internal/store/chunk_spans.go:17, C:internal/store/chunk_text.go:106-127. | Repro S2: `spans1024` / `spans4096` / `plain`: `2 chunks, full token has 0 hits`. The same split in `chunk_markdown.go` and `chunk_json.go`: read only, not run. | Put the whole token (at most 128 chars each side) in the `Title` of the chunk before a mid-token cut. Both FTS tables index title; content bytes stay, so the in-order read is unchanged. S. | wrong result (silent miss) | ranking goldens insert stored chunks, so no change; `ChunkSpans`/`ChunkPlainText` unit tests that expect empty titles need a look |
| S3 | f466969e, v2.2.21 (U:src/core/store/fts.ts:642 `tokenMatches`, snippet.ts) | The store matches by porter stem and without accents, but the snippet looks for the term as typed. Query `deploiement` against a chunk with `déploiement`, `loi ket noi` against `LỖI ... kết nối`, or `failing` against `failed` returns the START of the chunk, without the matched line. C:internal/store/snippet.go:278 (`find`). This hits Vietnamese logs and text directly. | Repro S3: all 4 queries `snippet misses the target line; starts "[10:00:00] INFO step 0 ok: ..."`. A throwaway prototype of the fix made S3 pass. | For terms with no literal position, ask the store tokenizer which row words match. Reuse `queryStems`' in-memory FTS5 table; do it in one pass (one word per line + `highlight()`, as upstream), not one stem call per word. M. | wrong result (hit shown without the matching text) | prototype ran with all `internal/store` and `internal/mcpserver` Golden/V2/Snippet/Units tests passing; no hook path |
| S4 | b7d89c95 (#1602), v2.2.23 (U:src/core/sandbox/fetch.ts:158 `bodyText`) | `ctx_index url` reads every body as UTF-8. A `charset=iso-8859-1`, `windows-1252`, `Shift_JIS` or `utf-16le` page, or an HTML `<meta charset>`, is indexed with U+FFFD or NULs. C:internal/fetch/fetch.go:103. | Repro S4: `body="caf� d�ploiement" want "café déploiement"`; same for Shift_JIS, meta and UTF-16. | Decode by the declared label only (header, else HTML meta in the first 1024 bytes) with `golang.org/x/net/html/charset.Lookup` (`x/net` is already a direct dependency). No declared label stays UTF-8; do not use the windows-1252 default of `DetermineEncoding`. S. | wrong result | fetch goldens unaffected for UTF-8 cases (not re-run) |
| S5 | e4b84548, v2.2.23 (U:src/core/store/fts.ts:480 `CJK_SCAN`) | A 1-2 letter CJK word inside a run has no hit: unicode61 keeps the run as one token and trigram needs 3 letters. `管理`, `系统`, `天気`, `검색` against text that contains them: 0 hits. C:internal/store/ranking.go (porter + trigram only). | Repro S5: `管理: 0 hits` (and 3 more); the 3-letter `数据库` hits. | When porter and typo give nothing and a query word is 1-2 CJK letters, scan chunk text in scope with `instr`, ordered by the same tiers. S. | wrong result (only for CJK content) | no golden holds CJK search text (`v2-state.json` has CJK, no search) |
| S6 | b7d89c95 (#1603), v2.2.23 (U:src/core/sandbox/fetch.ts:117 `decodeBody`) | A server that sends `Content-Encoding: deflate`, `br` or `x-gzip` although Go asked only for `gzip` gets its compressed bytes indexed as text, with no error. `gzip` itself is decoded by Go. C:internal/fetch/fetch.go:95-103. | Repro S6: `x-gzip`/`deflate`/`raw-deflate`/`br: indexed garbage without error`. | Smallest: after `RoundTrip`, fail on any non-empty, non-`identity` `Content-Encoding` left on the response (Go removes it when it decodes). Decoding deflate/br is optional and br needs a dependency. S. | wrong result, rare | none |
| S7 | 8272f161, v2.2.22 (U:src/core/store/fts.ts:443) | Typo correction mixes UTF-16 lengths with SQLite `length()` (code points), so a one-letter typo in a word outside the BMP (CJK Extension B, Deseret, Gothic) finds nothing. C:internal/store/typo.go:80 and :122. | Repro S7: `typo "𠀁𠀂𠀉𠀄𠀅": 0 hits, want 1`. The Cyrillic (BMP) case passes. | Use `[]rune` for `lo`/`hi`, the window and `levenshtein`. S. | cosmetic (practically unreachable here) | BMP results unchanged, so goldens unchanged |
| S8 | 2adf2988, v2.2.24 (U:src/core/sandbox/fetch.ts:36, :50) | (a) `2001:2::/48` is classified public, so `CMGO_FETCH_STRICT=1` allows it. (b) Strict mode with a dual-stack Fake-IP resolver: the probe accepts only IPv4 in 198.18/15, so every fetch is blocked. C:internal/fetch/ip.go:30-65, :99, :116-133. | (a) repro S8: `2001:2::/48 is classified public`. (b) read only, not run. | Add the /48 to private; let the probe and the exemption accept `2001:2::/48` and `fc00::/18`. S. | (a) security, very low (benchmarking range), strict mode only; (b) false block, strict mode only | none |

## 2. Not affected

| Upstream | Why | Proof |
|---|---|---|
| 26cca667 (#1595) re-index keeps old text | `Index` deletes the (project, worktree, label) source before inserting, for path, URL and content. An unchanged re-index gets a new handle (upstream keeps the old one): cosmetic. Files removed from a folder keep their sources in both. | C:internal/store/index.go:18-25, :115 |
| 0db5852f (#1587) two openers migrating | `user_version` is read again inside an IMMEDIATE transaction. | C:internal/store/store.go:258, :326-350; `open_concurrent_test.go` |
| 397e1dc6 (#1572) one source read by rowid span | Migration 9 `first_chunk`; FTS5 plans `rowid BETWEEN` as a range. | C:internal/store/chunkrange.go; docs/superpowers/specs/2026-12-06-cmgo-upstream-storage-design.md:51 |
| 610cb0cc (#1524) slow retention | Deletes go by rowid range per source. They do run before serving (C:cmd/cmgo/serve.go:73), not after the first reply; only a NULL `first_chunk` row scans. | C:internal/store/chunkrange.go:24-63 |
| ba53c52c (#1559) rows never age while a host is live | cmgo ages by `indexed_at` and `last_event_at`; there is no live-owner skip. | C:internal/store/store.go:403-430 |
| 5aae64e9 dead-project sweep race | No such sweep (one shared DB). | C:internal/store/store.go `CleanupIfDue` |
| 06d6cdd8 (#1611) unbounded output / body | Output is capped at 100 MiB, fetch body at 50 MiB after gzip decoding. | C:internal/executor/runtime.go:34; C:internal/fetch/fetch.go:51, :95-99 |
| 29149c45 (#1575) intent loses the best match | OR over terms already, and 1024 B chunks always fit the 4096 B preview. (`select.ts`; read only, not run.) | C:internal/store/search.go `RankChunks`; C:internal/mcpserver/execute.go:23, :155-200 |
| 8567571b (#1518), 2591cb00 (#1617) proxy env | cmgo uses no proxy at all, on purpose (a proxy would bypass the dial-time IP check). | C:internal/fetch/fetch.go:78 |
| c60b82d1 (#1623) WAL checkpoint inside a hook | Read only, not measured. Autocheckpoint stays at SQLite's default, so whoever commits keeps the WAL near 1000 pages; upstream's multi-GB backlog needs its spool. A hook can still pay for one checkpoint. | C:internal/store/store.go:258-262 (no `wal_autocheckpoint` pragma) |
| 2591cb00 (#1618) word table parity | JS Unicode table parity; cmgo has no such table. | n/a |

**Goldens.** None of the v2.2.25 changes to `snippet.ts`, `words.ts`, `chunk.ts`, `select.ts`, `fts.ts` should change a committed `testdata/golden/v2-*.json` case:

- `snippet.ts`: only terms with no literal position change. A prototype of that rule in cmgo left all Golden/V2/Units tests in `store` and `mcpserver` green. This tests cmgo's reimplementation, not v2.2.25 itself.
- `words.ts`, `fts.ts` (CJK scan, code-point typo): the goldens have no CJK or non-BMP search text (`v2-state.json` has both, but runs no search).
- `chunk.ts`: the new title appears only at a mid-token cut and no reply shows it; `v2-ranking.json` inserts stored chunks.
- `select.ts`: the execute preview is not in the goldens (`execute:intent-or`).

## 3. Skipped as out of scope

- Spool: bb627d73 (#1580, #1586). Recall / unit ranking: f185ebe1 (#1623). Host session on `--continue`: 3ab8d19f (#1531, `entries/server.ts`). Doctor node file: 00140499.
- Policy parts of search/index/fetch, owned by the policy agent: 217dc06f, b5e79bcf, 5b166985, 8fb93931, 5baa06e0, 987f6df2.

## 4. Open questions

1. S1 against an earlier choice: `ctx-purge` SKILL.md says "deletes that session's events only. Other sessions and the knowledge base stay" (TS-fork behavior, C:internal/store/purge.go comment). Upstream changed it after a user report. Recommendation: port it. A user who purges a session expects the text it indexed to be gone.
2. 49f6d606 (hook stops before a table rebuild): cmgo hooks run every pending migration themselves (C:internal/store/store.go:326). Nothing is pending on an up-to-date DB. A future migration that copies `chunks` would run inside a hook after an upgrade. Recommendation: nothing now; remember it when adding such a migration.
3. Upstream keeps every text under one content label (#1489); cmgo replaces it. This predates this range and was not changed here.
