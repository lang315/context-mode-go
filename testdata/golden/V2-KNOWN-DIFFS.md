# Known differences: cmgo vs the v2.2.7 goldens

`v2-tools.json` in this directory is the output of the upstream context-mode
v2.2.7 handlers (`tools/golden-gen/gen-v2.mjs`, one fresh DB per case, temp
paths as `<PROJ>` and pids as `pid <PID>`). Upstream surface spec §4 allows
only the differences listed here. `TestGoldenV2` in
`internal/mcpserver/golden_v2_test.go` holds the same rows (`v2Known`): it
applies each rewrite to v2's text before comparing, fails if a row no longer
applies, and fails if any unlisted case differs.

`v2-search.json` is the same generator's search set (`ctx_search`,
`ctx_purge` and the Bash handle line). `TestGoldenV2Search` in
`internal/mcpserver/golden_v2_search_test.go` replays it the same way and holds
its rows in `v2SearchKnown`. It seeds each setup source as v2 stores it: the
text without its final newline, in session `gen`, chunked by `ChunkSpans`.

`v2-index.json` is the index set (`ctx_index` `path` and `content`, and
`ctx_execute` `file` outside and missing). Its `fixtures` array is the file
tree the generator wrote under the scratch project; `TestGoldenV2Index` in
`internal/mcpserver/golden_v2_index_test.go` recreates it in the harness
project and replays each case on a fresh DB, with its rows in `v2IndexKnown`
(none today). The harness client declares roots with an empty list, so an
outside path asks once and then gets `OUTSIDE_ROOT`.

`v2-state.json` is the state set: v2's `renderState` on journal rows, with
no DB (PR 4 spec §9). `TestGoldenV2State` in `internal/state/golden_test.go`
maps each row to a cmgo event or source (prompt to `user_prompt`, edit to
`file_edit`, decision to `decision_question`, a failed cmd to `error_tool`,
index to a source with the row's seq as its id), renders with v2's `more:`
tail, and holds its rows in `v2StateKnown`.

The goldens cover only replies that depend on neither ranking nor chunking.
Ranking-dependent bodies (the execute preview, batch sections, search hits)
are unit-tested against cmgo's engine until PR 6.

| Row | Case | Rewrite / handling | Reason |
|---|---|---|---|
| batch-label | `b-footer` | `source:"ctx_batch:1:1"` becomes `source:"ctx_batch:1"` | Spec §7: a batch source is labelled `ctx_batch:<serial>`. cmgo has no turn counter, so it drops v2's `<turn>:` part. |
| batch-exit-chunks | `b-exit` | Not compared; `TestBatchReplies` ("exit line") pins `exit 4\n## a\na` | v2 indexes both command outputs as one chunk, so its section also shows the second block's `$ exit 4` marker. cmgo chunks each block on its own (`ChunkSpans`), so the hit is the first block only. A chunking difference (spec §4), compared again when PR 6 ports v2's chunker. |
| handle-escape | none (hook output) | Note only: `h-line` compares `compact.HandleLine` and matches | cmgo's posttooluse Bash compaction prints `Full output: "<path>" (Read it with offset and limit; they count lines.)` (or `Full stdout:`, or `(a line is too long for Read; use ctx_search.)`) and then the handle line; only when no file holds the output does the handle line end with ` Verbatim: re-run the command with "# cmgo:full" at the end.` v2 has neither line. |
| state:error-line | `formats` | `error #6 Bash: Bash:npm test` becomes `error #6: Bash:npm test` | PR 4 spec §3.1: cmgo's `error_tool` event has no tool name, so its line is `error #<id>: <first line>`. |
| state:source-line | `formats` | `indexed docs-a` becomes `source s2: docs-a` | Q57: cmgo lists the session's sources by handle, `source s<base36 id>: <label>`; it has no `index` journal rows. |
| execute:intent-or | none (ranking-dependent) | Note only | The `ctx_execute` preview ranks the intent with OR over prefix terms (`"w"*`, v2 stopwords) and `bm25(chunks, 1.0, 1.0)`. v2 ranks ALL words, which with 1024 B chunks usually matches no chunk and falls back to the tail (PR 6b spec §8). |
| ranking:vocab-shared | none | Note only | `chunks_vocab` covers every project in cmgo's shared DB; v2 keeps one DB per project. A typo correction can pick a term that exists only in another project's sources (PR 6b spec §12). |
| ranking:same-above-budget | none (needs a reply near the cap) | Note only | The `Same as above:` line counts against the 16384 B cap with the `More:` reserve and is left out whole when it would pass it. v2 does not budget it and lets `capBytes` cut it mid-label. Test: `TestSameAboveBudget`. |
| snippet:lower-case | none | Note only | Go's `strings.ToLower` keeps the byte length for characters like `İ`, where JS `toLowerCase` grows it, so the snippet match window can differ for such text. |
| batch:cut-notice | none | Note only | v2 prints the `ctx_batch` cut notice as `<cause> Indexed <n> of <total> B.` cmgo prints the cause only, because it has no ingest budget to report. |
| execute:hold-note-after-failure | none | Note only | v2 adds `BACKGROUND_HOLD_NOTE` also after a non-zero exit; cmgo does not (`internal/executor/run.go`, the `shortcut:` comment: Go reports a held pipe, `ErrWaitDelay`, only for a zero exit). |
| execute:signal-output | none | Note only | After a signal death v2 replies with the `Killed by signal` line only; cmgo adds the output printed before it. |
