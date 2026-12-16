# PR 6 facts from live data

Date of run: 2026-12-06. Data is read-only: a `.backup` copy of the live DB (schema v7) and the Claude Code transcripts. Scripts are in the session scratch dir. Counts only, no content.

## Caveats

- The live transcripts show the older reply format (tool names `ctx_batch_execute`, `ctx_fetch_and_index`, `ctx_execute_file`; `Throttle:` footers; `Indexed N sections`). The v2 head line `exit <code> · <n> B` and the `[label (...)` preview never appear. Q3 therefore uses the older markers.
- Transcripts: 2,081 files (main and `subagents/`), test projects excluded (project dir contains `scratchpad` or `-e2e`, or starts with `-private-tmp`), lines with `timestamp >= 2026-11-06`. 206 files have at least one `mcp__cmgo__` call.
- Tool calls, since 2026-11-06 and all time: not split. All-time counts of `"name":"mcp__cmgo__ctx_*"` in all files: ctx_execute 1,873, ctx_search 1,275, ctx_batch_execute 715, ctx_fetch_and_index 508, ctx_execute_file 285.

## 1. Index content

Method: `sources` joined to `chunks` (FTS5, `length(content)`) and `source_text`. Kind is the label prefix. DB has 136 sources, 2,216 chunks, 3,012,157 chars of chunk text, all indexed 2026-11-22 to 2026-12-06. 6 sources have a session id.

| Kind (label) | Sources | Chunks | Chunk text (chars) | Chunks per source p50 / p90 / max |
|---|---|---|---|---|
| `batch:<labels>` (ctx_batch) | 58 | 684 | 999,169 | 7 / 25 / 60 |
| `<name>::<url>` (fetch and index) | 27 | 1,080 | 1,555,195 | 13 / 175 / 262 |
| `bash:toolu_...` (Bash compaction) | 50 | 444 | 451,647 | 5 / 19 / 82 |
| `execute:python` (ctx_execute) | 1 | 8 | 6,146 | 8 |
| all | 136 | 2,216 | 3,012,157 | 6 / 35 / 262 |

- No `session-events` source and no imported source exists in `sources` (session events live in `session_events`, 17,355 rows).
- Chunk types: 2,108 prose, 108 code.
- `source_text` holds 6 rows only (62,666 bytes).
- JSON arrays: 0. Method: first chunk (lowest rowid) of each source, trimmed, starts with `[`: 15 sources. For each, all chunks joined: none parses as JSON (they are Markdown link lists or WebIDL). Labels ending `.json`: 0 (2 labels contain `.json` inside the text, first chunks do not start with `[`). So no JSON array source exists in this DB, and no row-count data for JSON.

## 2. Search use in transcripts

Method. Call = `tool_use` named `mcp__cmgo__ctx_search` or `mcp__cmgo__ctx_batch_execute`. Queries per call = length of `input.queries`. Reply = text of the matching `tool_result`. Replies that start with `Permission to use`, `MCP tool`, `File access blocked` or `Error` are dropped (22 search, 5 batch). Empty = the text `No results found.` in a section (sections split by `\n\n---\n\n`). Hit = block under a `--- [... | label] ---` header; the same-source test counts hit headers per label in one reply. Reword proxy = in the next 2 tool calls of the same transcript there is a `ctx_search` whose query list differs and shares at least one word (`\w+`, lowercase) with this call's queries.

ctx_search:

| | Main | Subagent | Total |
|---|---|---|---|
| calls | 276 | 96 | 372 |
| replies counted | 254 | 96 | 350 |
| queries per call p50 / p90 / max | 3 / 4 / 14 | 3 / 8 / 22 | 3 / 5 / 22 |
| reply chars p50 / p90 / max | 3,226 / 8,859 / 30,231 | 3,491 / 12,076 / 18,812 | 3,283 / 9,834 / 30,231 |
| reply chars total | 988,490 | 484,620 | 1,473,110 |
| replies with at least one empty section | 136 | 7 | 143 (41%) |
| replies with all sections empty | 77 | 1 | 78 (22%) |
| empty sections / all sections | 251 / 690 | 10 / 345 | 261 / 1,035 (25%) |
| replies where one source has 3+ hits | 108 | 45 | 153 (44%) |
| replies where one source has 5+ hits | 46 | 21 | 67 (19%) |
| reworded ctx_search within next 2 calls | 29 | 37 | 66 (19% of replies) |

Any `ctx_search` or `ctx_batch_execute` in the next 2 calls (no wording test): 104 of 350 search replies. In subagents this is 70 of 96, because they search in runs; so it is a weak proxy. The word-overlap number is the better one.

ctx_batch_execute:

| | Main | Subagent | Total |
|---|---|---|---|
| calls | 96 | 86 | 182 |
| replies counted | 92 | 85 | 177 |
| queries per call p50 / p90 / max | 4 / 7 / 10 | 5 / 10 / 16 | 5 / 8 / 16 |
| reply chars p50 / p90 / max | 18,060 / 35,306 / 46,994 | 15,689 / 30,739 / 44,320 | 16,779 / 32,771 / 46,994 |
| reply chars total | 1,846,078 | 1,409,751 | 3,255,829 |

- Batch replies have no `No results found.` text and no hit headers in this format, so same-source and empty shares do not apply.
- A `ctx_search` follows a batch reply within 2 calls in 15 of 177 cases (8%); reworded overlap in 11 cases.

## 3. ctx_execute replies that did not fit

Method. Reply of `ctx_execute` or `ctx_execute_file` (1,001 counted: p50 2,563, p90 9,292, max 46,462 chars, 4,217,132 total) that matches `ctx_search\(queries|Indexed \d+ sections|sections matched` (older pointer and intent lines). The v2 head line `exit N · n B` has 0 matches in transcripts.

- Not-fit replies: 8 (2 in subagents). Size p50 2,776, p90 and max 3,462 chars.
- A `ctx_search` call within the next 2 calls: 4 of 8. With a `source` parameter: 0 of 8.
- Related, fetch and index: 119 replies (p50 3,358, p90 5,818, max 9,007 chars). 68 are followed by a `ctx_search` within 2 calls; 11 use the same `source` label as the fetch call. 84 replies carry the `ctx_search(queries: [...], source: "<label>")` pointer.
- Handle form `s<base36>` cannot be tested: it is absent from these transcripts.

## 4. Snippet cut marker

Method. The marker in code is `…` (U+2026): `internal/store/snippet.go` `ExtractSnippet` puts it at a cut edge of each ±300 char window, and `"\n…"` after a head cut when there is no match. In replies I count hit blocks whose body (after the `### title` line, without the throttle footer) contains `…`. The marker can also come from source text, so this is an upper bound.

- Main: 296 of 788 hit blocks contain `…` (38%); 122 of 254 replies have at least one.
- Subagent: 54 of 452 hit blocks (12%); 22 of 96 replies.
- Total: 350 of 1,240 hit blocks (28%); 144 of 350 replies (41%).
- Chunk size context: chunk text averages about 1,360 chars (3,012,157 / 2,216), so a cut is mostly a window around the match, not a head cut.
