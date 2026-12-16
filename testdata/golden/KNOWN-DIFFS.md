# Known differences: cmgo vs TS golden output

The golden files in this directory are TS output (`tools/golden-gen/gen.mjs`,
TS commit `a5e6dd31`). Spec success criterion 3 allows only the differences
listed here. Each one has an ID and the golden case IDs it touches. The Go
tests skip or normalize exactly these cases and fail if a listed difference
goes away (so this list cannot go stale silently).

Case ID forms: `chunks:<path>`, `terms:<path>` (store); `html:<path>` (fetch).
The TS search, snippet and sanitize goldens and `tools.json` are deleted, with
the `gen.mjs` phases that wrote them: v2.2.7 ranking, snippets and replies are
covered by `v2-search.json` and `v2-ranking.json`.

## Bugs (parity bugs, not by design)

These cases assert the **current Go output**, pinned in the test, until the
bug is fixed or the spec is changed. When the Go code changes, update the pin
and this list together.

| ID | Cases | Test | Description |
|---|---|---|---|

## By design: PR 6b (ranking spec §6)

`TestGoldenChunks` compares these cases with every expected title set to `""`
(`titleEmpty` in `golden_test.go`) and fails if the TS golden already has empty
titles. The inline TS pins in `chunk_text_test.go` and `chunk_json_test.go` use
`checkPlain` the same way.

| ID | Cases | TS | cmgo |
|---|---|---|---|
| `chunks:title-empty` | `chunks:logs/long.log`, `chunks:logs/sections.log`, `chunks:logs/short.log` (plain text), and the plain-text fallback of invalid JSON | A text chunk is titled by its first line, `Output`, `Section N` or `Lines a-b` | `ChunkPlainText` and `ChunkSpans` give every chunk the title `""`, as v2's text chunks have. Titles are never shown; this changes ranking only. |

## By design: Turndown vs html-to-markdown v2 (spec §5.2)

Applied by `internal/fetch/golden_test.go` (`htmlNormalizers`, `htmlKnown`)
to both outputs, in the order listed per case:
`html:html/strip.html` = title, strike, list, escape;
`html:html/table.html` = title, list, table-delim, table-headless.

| ID | Cases | Turndown (TS) | html-to-markdown (cmgo) |
|---|---|---|---|
| `html-title` | `html:html/strip.html`, `html:html/table.html` | Keeps the `<head><title>` text as the first line | Drops `<head>` entirely |
| `html-strike` | `html:html/strip.html` | `~legacy~` | `~~legacy~~` |
| `html-list` | `html:html/strip.html`, `html:html/table.html` | Markers padded to 4 columns (`*   x`, `1.  x`), nested lists indented by 4 | `* x`, `1. x`, nested by 2, plus a whitespace-only line before a nested list |
| `html-escape` | `html:html/strip.html` | Decodes `&lt;` `&gt;` `&amp;`; escapes `\*` and `\]` | Keeps `&lt;Pool&gt;`; leaves `*` and `]` unescaped (both escape `[` and `_`) |
| `html-table-delim` | `html:html/table.html` | Delimiter row `\| --- \| --- \|` | `\|---\|---\|` |
| `html-table-headless` | `html:html/table.html` | A `<table>` without `<th>` stays raw HTML | Rendered as a Markdown table with an empty header row |

Everything else in both pages matches: ATX headings, fenced code with
language, `**bold**`, `_em_`, links with titles, images, `* * *` rules,
hard line breaks, blockquotes, and removal of script/style/nav/header/footer/noscript.

## By design: spec §2.2

No golden case differs because of a §2.2 item, so none is skipped:

- `executor:python-counters`: `ctx_execute` counts the bytes a Python run reads through
  `open()`/pathlib and receives on sockets (TS counts JS/TS only). No golden case runs
  Python through stats, so none is skipped. Spec: `2026-10-22-cmgo-python-sandbox-bytes-design.md`.
- `stats:kept-not-measured`: the `ctx_stats` `ctx_execute` row ends with `· N not measured`,
  and the `All projects` line has `· N ctx_execute calls not measured` (`call` when N is 1), when `ctx_execute` ran
  code cmgo cannot count (shell and the other languages, detached background runs; TS has no
  such field). No golden case runs such a call through stats, so none is skipped. Spec:
  `2026-10-22-cmgo-kept-not-measured-design.md`.
- `stats:lifetime-split`: the `All projects` line of `ctx_stats` and the statusline `lifetime`
  show measured sandbox bytes only (`stats_totals`); hook-estimated `bytes_avoided` is no longer
  added to them. The session line `Redirected by hooks` excludes Read tips (the Read still runs)
  and ends with `(estimated)`. No golden case reads these lines, so none is skipped. Spec:
  `2026-10-22-cmgo-stats-measured-vs-estimated-design.md`.
- `stats:kept-cap`: `bytes_kept` of one call is capped at 30000 bytes (`mcpserver.MaxKeptPerCall`,
  about what one Bash result carries into the context), and migration 5 caps older rows and
  the lifetime totals the same way. TS records `raw - returned` uncapped, so one `ctx_execute`
  that downloaded 750 MB counted 750 MB kept. Migrated rows are an upper bound (`calls * 30000`),
  and the TS text `(N% of X processed)` now understates what a run read. No golden case records
  such a call, so none is skipped. Spec: `2026-10-22-cmgo-stats-measured-vs-estimated-design.md` §9.
- `stats:bash-compact`: `tool_stats` has a `bash-compact` row per session (`server_id` `hook`,
  window = the session) for the Bash results `cmgo-hook` compacted, counted in `stats_totals` too,
  so `ctx_stats` lists `bash-compact` and lifetime includes it. TS has no such tool. No golden case
  records one, so none is skipped. Its bytes count toward the session's processed total like the ctx_* tools. Spec: `2026-10-27-cmgo-bash-compact-design.md`.
- `stats:by-agent`: the "This session" section of `ctx_stats` ends its tool rows with a `By agent`
  block when the session is linked and a subagent made at least one ctx_* call: `main session`
  (the session's totals minus the subagent rows), then one row per subagent type, in the tool row
  format. The rows join `tool_calls` (one per call, keyed by Claude Code's `_meta["claudecode/toolUseId"]`)
  with `call_agents` (written by the PostToolUse hook). The `main session` row also holds the
  subagents' Bash compactions, since they share the session's `bash-compact` row
  (`2026-12-07-cmgo-subagent-compact-design.md` §5). The TS fork has no such block. No golden
  case runs such a call, so none is skipped. Spec: `2026-12-06-cmgo-upstream-stats-design.md` §2.
- Fetch transport, one-DB layout, no mmap, busy handling, dropped platforms:
  not observable in these outputs.

## Not compared

- HTML chunks: only the HTML → Markdown text is compared; its chunks follow
  from the Markdown chunker, which `chunks.json` covers.
