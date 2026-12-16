# Known differences: cmgo vs the v2.2.7 goldens

`v2-tools.json` in this directory is the output of the upstream context-mode
v2.2.7 handlers (`tools/golden-gen/gen-v2.mjs`, one fresh DB per case, temp
paths as `<PROJ>` and pids as `pid <PID>`). Upstream surface spec §4 allows
only the differences listed here. `TestGoldenV2` in
`internal/mcpserver/golden_v2_test.go` holds the same rows (`v2Known`): it
applies each rewrite to v2's text before comparing, fails if a row no longer
applies, and fails if any unlisted case differs.

The goldens cover only replies that depend on neither ranking nor chunking.
Ranking-dependent bodies (the execute preview, batch sections, search hits)
are unit-tested against cmgo's engine until PR 6.

| Row | Case | Rewrite / handling | Reason |
|---|---|---|---|
| batch-label | `b-footer` | `source:"ctx_batch:1:1"` becomes `source:"ctx_batch:1"` | Spec §7: a batch source is labelled `ctx_batch:<serial>`. cmgo has no turn counter, so it drops v2's `<turn>:` part. |
| batch-exit-chunks | `b-exit` | Not compared; `TestBatchReplies` ("exit line") pins `exit 4\n## a\na` | v2 indexes both command outputs as one chunk, so its section also shows the second block's `$ exit 4` marker. cmgo chunks each block on its own (`ChunkSpans`), so the hit is the first block only. A chunking difference (spec §4), compared again when PR 6 ports v2's chunker. |
