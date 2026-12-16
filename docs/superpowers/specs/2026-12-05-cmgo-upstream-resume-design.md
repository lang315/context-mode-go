# cmgo upstream sync PR 4: state block, ctx_resume, decisions, persisted Bash output: design

Date: 2026-12-05. Status: decisions approved by the owner (Q55-Q75, §11). This spec covers PR 4 of the upstream v2 sync:

- After a compaction, the ~10,000-character directive is replaced by v2's state block of at most 2,048 B (T3, H15), with `source sN` lines (H7).
- A new `ctx_resume` tool returns the same block on demand, or one whole event (T3).
- Decision capture gains every question of an `AskUserQuestion` call (H9). v2's option-echo rule is not ported (Q72).
- A Bash output that Claude Code persisted to a file is read and indexed whole (H5).
- A Bash source's label names what it holds (Q71).

It is stacked on PR 3 (#24).

## 0. Context

Inputs:
- Gap reports in `docs/superpowers/research/2026-12-04-upstream-v2/`: `gap-tools.md` (T3), `gap-hooks.md` (H5, H7, H9, H15).
- Fact reports `pr4-facts-upstream.md` (v2 code, cited `U:`) and `pr4-facts-cmgo.md` (cmgo code, cited `G:`).
- Spike report `pr4-persisted-spike.md`.

Refs: `U:` is upstream v2.2.7 `src/core/` (`593777a`). The parity rule of the PR 2 spec (§0) holds: v2 is the reference for what this PR ports.

Facts checked for this spec:
- v2 on Claude Code has no PreCompact hook. It renders the state block inside `SessionStart` with source `compact` (`U:hooks/dispatch.ts:164-184`), and injects the whole block (`compactSummary:"none"`, `U:adapters/table.ts:34`).
- Claude Code never sets a turn in hook rows, so in v2 every age is 0 and a score is its weight times the repeat bonus. Recency plays no part on this host.
- v2 never marks a Claude Code Bash error resolved: its error key and its success key differ (`U:compaction/candidates.ts:67-80`).
- The spike, in a real Claude Code 2.1.337 session, showed four things:
  - A Bash `tool_response` over the inline limit carries `persistedOutputPath` and `persistedOutputSize`.
  - The path is `<claude dir>/projects/<project slug>/<session id>/tool-results/<file>`, and its session id component equals the hook's `session_id`.
  - The hook's `stdout` holds the first 30,000 characters.
  - An `updatedToolOutput` replacement is honoured. Claude Code then drops its own preview and file path.
- Current bug, from the spike: `compactBash` skips only outputs over 30,000 B. A persisted ASCII output arrives with exactly 30,000 B of `stdout`, so cmgo compacts and indexes that head only, and its replacement drops Claude Code's file path. The rest of the output is lost to the model.

## 1. Scope

| Item | Gap ids |
|---|---|
| State block of at most 2,048 B on SessionStart `compact`; the directive and `AutoInjection` are removed | T3, H15 |
| `source sN: <label>` lines for this session's sources | H7 |
| `ctx_resume({session?, seq?})` | T3 |
| `ctx_search` `source:"session-events"` honours `scope:"session"` | follow-up of T3 |
| `AskUserQuestion`: every question | H9 |
| Persisted Bash output read, indexed and replaced | H5 |
| Bash source label `bash:<intent>#<tool_use_id>` | follow-up of H7 |

Not in scope: v2's per-prompt recall (H4, not ported), v2's line units in `ctx_resume`, PreCompact changes (`CompactSession` stays as it is), the event categories the old directive read but the block does not (they stay captured and reachable through `ctx_search`).

## 2. Event model (Q55)

The block is rendered from the existing `session_events` rows of the session and its `sources` rows. No migration. The event `id` plays v2's `seq`.

Every read filters on both the session id and the project key. cmgo keeps one DB for every project, while v2 opens one DB per project. Without the project filter, a `session` input naming another project's session would return that project's prompts and file text. `Store.SessionEvents(sid)` filters on the session only, so the block uses a new read with `project = <ProjectKey> AND session_id = ?`, in id order.

Each line kind comes from these rows:

| Line kind (v2 section) | Rows | Key (one line per key) | Repeat count |
|---|---|---|---|
| `now` (last request, pinned) | newest `user_prompt` | none | 1 |
| `asked` (earlier requests) | every other `user_prompt` | none | 1 |
| `error` (open errors) | `error_tool` | first line of `data` | rows with that key |
| `edited` (changed files) | `file_edit`, `file_write` | `data` (the path) | rows with that path |
| `decided` (decisions) | `decision_question` (§6) | the question | rows with that key |
| `source` (indexed sources) | `sources` rows of this project with `session_id` = the session | none | 1 |

- The line for a key takes the newest row of that key.
- A `decision` event (the prompt-shape heuristic in `capture/user.go`) is not a decision line: its text is the user's prompt, which is already an `asked` or `now` line (Q73).
- Every `error_tool` row counts as open (Q66). cmgo has no success row to match, and v2 never resolves a Claude Code Bash error either.
- Rows with empty `data` give no line.
- Counts run lower than v2's in real use. The store drops an event that repeats one of the session's last 5 rows with the same type and data, so `xN` and the error repeat bonus undercount. At the 1,000-event cap, eviction drops priority-2 rows (errors, decisions) before priority-1 rows (prompts, file events). Tests of counts call the renderer with event slices; hook-level tests do not assert v2 counts.

## 3. State block (Q56, Q57, Q59, Q68, Q69)

Port of `U:compaction/render.ts`, `candidates.ts` and `score.ts`, in a new hook-linkable package `internal/state`. It must not import `mcpserver`, `executor` or `fetch`.

### 3.1 Lines

All sizes are UTF-8 bytes. `firstLine(s)` is the first line of `s` that has text (leading blank lines skipped), with `\r` replaced by a space (`U:candidates.ts:30-36`).

- Open tag `<context_mode_state session="<session id>" upto="<max event id of the session>">`. With no event, `upto="0"`.
- `now: ` + firstLine(prompt).
- `error #<id>: ` + firstLine(data). This is a deliberate difference from v2, which writes `error #<seq> <tool>: <key>`; cmgo's error event has no tool name.
- `edited <path> x<count>`.
- `decided #<id>: ` + firstLine(data).
- `asked #<id>: ` + firstLine(prompt).
- `source s<base36 id>: <label>`. v2's hook path writes `indexed <key>`; cmgo has no `index` journal rows, and a handle is directly callable.
- `more: <P>ctx_search(queries:<JSON array><M>)`. `<M>` is `, source:"session-events", scope:"session"` in cmgo. v2 has `, scope:"session"` only; cmgo's session events are a reserved source. The renderer takes `<M>` as an input, so the golden test (§9) can run v2's form: the `more:` line length enters the budget, and a different form would change which lines are chosen.
- Close tag `</context_mode_state>`.
- Lines are joined with `\n`, with no trailing newline.

`<P>` is `mcp__cmgo__` in the hook output and empty in the `ctx_resume` reply (Q68). A pointer line is the same: `#<id> (<N> B) <P>ctx_resume(seq:<id>)`.

Section order: open tag, `now`, then errors, edited, decided, asked, source (each in id order), then `more`, then the close tag. v2's order has `indexed` last before `more`; `source` takes that place.

### 3.2 Candidates and score

- Per-section cap of 85 newest candidates (`MAX_CANDIDATES`). Then a total cap of 340: drop the lowest ids among the non-pinned candidates.
- Score = weight × bonus. Weights: error 900, decision 700, prompt (`now` and `asked`) 500, edit 400, source 200. `bonus = 1 + floor(log2(max(1, count)))`. No age decay (Q59: v2 on Claude Code has every turn at 0).
- A line whose text is over `POINTER_MIN` = 640 B is rendered as a pointer. Its `(<N> B)` is the byte length of the full line text, including the line's own lead (`now: `, `error #<id>: `, …). `<P>` is not part of that text. No line is ever cut. A `source` line is never a pointer: its id is a `sources` id, which `ctx_resume(seq:)` cannot read. A long one is shown whole when it fits the budget and is skipped otherwise. In v2 an `index` row is a journal row, so this differs only for a label over about 620 B.

### 3.3 Selection under budget (`U:render.ts:45-118`)

- `STATE_BUDGET` = 2048.
- `budget = 2048 - (bytes(openTag) + 1 + bytes(emptyMoreLine) + 1 + bytes(closeTag))`, where `emptyMoreLine` is the `more:` line with `[]`.
- The `now` line is always taken first. `used` starts at its rendered bytes + 1.
- Greedy loop over the rest: pick the highest `score × 0.7^k / bytes(text)`, where `k` is the number of lines already taken from that section; ties go to the higher id. Take the line if `used + bytes(rendered line) + 1 <= budget`, else skip it. A skipped line does not stop smaller lines from being taken.
- `more:` queries come from the skipped lines, in id order: the error's key, the edited path, or the decision's question. Skip duplicates and lines with no query (`now`, `asked`, `source`). Stop at the first query that would push the line past `budget - used`.
- The whole block is at most 2,048 B. A test asserts this for a 1,000-event session, the per-session event cap.

## 4. SessionStart (Q60)

- Source `compact`, with at least one event or one source for the session: print `routing.SessionStartLine` + `"\n"` + the block. `resume_completed` and `session_start` events are recorded as today.
- Source `compact` with neither: print `SessionStartLine` only.
- Sources `resume`, `startup`, `clear` and any other: print `SessionStartLine` only. v2's once-per-session "This session may have run before" hint is not ported; on resume, Claude Code reloads the whole transcript.
- A store open or read error prints `SessionStartLine` only and logs, as today.

The 10,000-unit fitting loop (`hookContextMax`, `resumeContext`), `memory.Directive`, `memory.AutoInjection` and their helpers are removed. `memory.AutoMemoryFiles` stays: `ctx_search` timeline uses it.

## 5. `ctx_resume` (Q58)

- Schema `{session: string, seq: integer >= 1}`, both optional, no other field. `ReadOnlyHint`, `IdempotentHint`, no destructive or open-world hint. It is registered after `ctx_index`, as the 9th tool.
- Description, verbatim from `src/prompt/tools/ctx_resume.md` (two lines):
  ```
  Example: `ctx_resume({})`. Required: none.
  Returns a summary of up to 2 KB for this session: the last task and user request, files changed, open errors, and search terms for ctx_search. A large row is shown as a pointer line instead of its full text; call `ctx_resume(seq: N)` with that line's number to read the full row. Call it with no `seq` to get the state block on demand. Use it after the conversation was compacted or resumed, before you repeat earlier work.
  ```
- Session: `session` when it is not blank, else `d.session()`.
- Every read, the block and the `seq` lookup, filters on `project = d.Cfg.ProjectKey` as well as the session (§2). A `session` or `seq` from another project gets the same replies as a missing one. A test covers both.
- Invalid arguments get the toolSpec checker's lines, as the other v2 tools do.
- Replies (v2 texts, `U:contracts/constants.ts:456-460`):
  - No session id: `ctx_resume: no session id — pass session or call from an active session.`, isError.
  - `seq` with no event of that id in this session: `ctx_resume: no row at seq <seq> for this session.`, isError.
  - `seq` found: the event's `data` whole, which is at most 32 KB (`MaxEventData`). It is not cut and not error.
  - No `seq`, and the session has no event and no source: `ctx_resume: no journal rows for this session yet.`
  - Otherwise: the block of §3 with `<P>` empty.
- Stats: recorded with raw 0, as `ctx_stats` and `ctx_search` are.

## 6. Decisions (H9, Q61, Q72)

The `AskUserQuestion` extractor in `internal/capture/decision.go` changes as follows (rule 1 of v2).

- Write one `decision_question` event (category `decision`, priority 2) per question of `tool_input.questions`, in order, whose answer is not empty. Data is `Q: <question> → A: <answer>`, where the answer is found as today (`answerText`).
- A question with an empty answer gives no event. The old `answer: <answer>` form and the empty-answer event go away.
- `capture/golden_test.go` cases that pinned first-question-only or empty-answer output move to the capture known-diff list (`internal/capture/golden_test.go`, documented in `HOOKS-KNOWN-DIFFS.md`) in the same change.

v2's rule 2 (option echo: store the offered labels when no answer came back, and match the next prompt against them) is not ported (Q72). It fires only when rule 1 writes nothing, and on Claude Code that does not happen: in local transcripts none of 839 answered `AskUserQuestion` results has an empty answer, and the other 13 results (user declines, input errors) never reach a PostToolUse hook. The live DB has 580 `error_tool` rows and none from a decline.

## 7. Persisted Bash output (H5, Q62, Q63, Q70, Q71)

In `compactBash`, when `tool_response.persistedOutputPath` is a non-empty string:

1. **Path checks.** All must pass, else the hook returns with no replacement, so Claude Code's own preview and path reach the model. This fixes the current head-only compaction.
   - The session id is not empty and holds no `/`.
   - `projects` = `<ClaudeDir>/projects`. `filepath.Rel(projects, Clean(path))` has exactly 4 components, none `..` and none empty. The second is the session id and the third is `tool-results`.
   - `Lstat` gives a regular file (a link is refused) of at most 1 MiB (`1 << 20`).
   - The realpath of the file equals the realpath of `projects` joined with the 4 components: no component below `projects` is a link, so a linked `<session id>` or `tool-results` dir that points at another session's files is refused.
   - A containment failure is logged to `hook-errors.log` as `persisted output path is outside this session's tool-results dir`, without the path. A size over the cap is not logged.
2. **Read.** Open with `O_RDONLY|O_NONBLOCK|O_NOFOLLOW`, fstat to require a regular file, and read at most 1 MiB + 1 bytes. Over 1 MiB, non-UTF-8 content, or a read error: no replacement.
3. **Compact the text.** The output is `compact.Output(<file text>, stderr)`. The persisted file holds stdout only: in 12 persisted results with a non-empty `stderr` whose files still exist, each file starts with the payload's `stdout` and its size equals `persistedOutputSize`, and `stderr` is not in it. The other skips stay as they are: `isImage`, empty `tool_use_id`, `# cmgo:full`, `routing.ReadsFiles`, `!MCPReady`, and a compact text not smaller than the output. The 30,000-B `MaxBytes` skip does not apply to a persisted output.
4. **Index.** Same pipeline as Bash compaction (Q70): the label of §7.1, `ChunkPlainText(text, 20)`, raw text in `source_text`, 48 h retention, one `bash-compact` stats row.
5. **Reply.** `compact.Text` over the whole text, ending in `HandleLine` + ` The whole output is also in <JS-quoted path>; Read it with offset and limit.` (`U:constants.ts:77-79`). There is no ` Verbatim: …` re-run line, because the file already is the verbatim output (Q74). The `updatedToolOutput` keeps today's four fields (`stdout`, `stderr` `""`, `interrupted`, `isImage` `false`) and never echoes the persisted fields.

The plan measured this hook on a 4 MiB persisted file (Q62): about 1.6 s per run with a fresh `tool_use_id`, linear at about 0.38 s per MiB, nearly all of it FTS5 inserts in `IndexBashOutput` (M1 Pro, load average about 3). At 2 MiB, one run on a fresh DB took 0.74 s, but the mean of 10 runs into one DB was 1.05 s: FTS5 inserts slow as the index grows, and the live DB is about 120 MB. The cap is therefore 1 MiB, and the gate is the mean of 10 runs into one DB. A larger persisted output gets no replacement: Claude Code's own preview and file path stay, and the model can still read the file.

### 7.1 Bash source label (Q71)

Every Bash compaction, persisted or not, indexes under `bash:<intent>#<tool_use_id>`. `<intent>` is the intent of the handle line (the trimmed `description`, else the command's first line), cut to its first line, with `\r` replaced by a space, then cut to at most 80 bytes at a UTF-8 boundary. The label stays unique through the id, and the 48 h retention (`label LIKE 'bash:%'`, `store.go:339`) still matches. No migration: existing sources keep `bash:<tool_use_id>`. `ctx_batch:<n>` and `ctx_execute:<…>` labels do not change. The `source` line of the block (§3.1) then reads, for example, `source s4f: bash:Run the store tests#toolu_01AB…`.

## 8. `ctx_search` follow-up (Q67)

With `source:"session-events"` and `scope:"session"`, `SessionEventsForSearch` filters on `session_id = <the session>`. An unknown session gives zero hits. Other scopes keep today's project-wide search. The block's `more:` line depends on this.

## 9. Goldens and tests (Q64)

Removed:
- `internal/memory` `Directive`, `AutoInjection` and helpers, with their tests.
- `testdata/golden/memory-directive.json`, `memory-autoinjection.json`, `MEMORY-KNOWN-DIFFS.md` and `tools/golden-gen/gen-memory.mjs`.
- The `sessionstart:context-cap` row of `HOOKS-KNOWN-DIFFS.md`, and the test that reads it.

Added:
- `testdata/golden/v2-state.json`, generated by hand by a new `gen-v2.mjs` phase in the scratch v2 copy (same rules as PR 2 and 3). Each case holds v2 journal rows and `renderState(rows, 0, undefined, P)` output for `P` = `""` and `mcp__cmgo__`. The cases follow `D:tests/0009-compaction-memory.test.mjs`: line formats and order, decisions, pinned oversize pointer, a 10,000-row journal within budget, `more:` queries.
- `TestGoldenV2State` maps each v2 row to a cmgo event (`prompt` to `user_prompt`, `edit` to `file_edit`, `decision` to `decision_question`) and renders with `<M>` = `, scope:"session"`, v2's `more:` form, so line lengths and the budget match v2 byte for byte.
- Budget-bound cases (the 10,000-row journal, the `more:` query cases) hold only prompt, edit and decision rows, whose line forms are the same in both. Rows of kinds whose lines differ (`toolerr`, `index`) appear only in small cases with no budget pressure. Those cases are listed in `V2-KNOWN-DIFFS.md` (error line form, `indexed` against `source`) and compared after their differing lines are removed. A case whose difference is not listed fails.
- Unit tests for §2 mapping, §3.3 selection (block ≤ 2,048 B at 1,000 events, a skipped line lets a smaller one in), §5 reply texts, §6 rule 1 (several questions, one empty answer), §7 every refusal (other session, outside dir, link, `..`, over 1 MiB, FIFO, non-UTF-8) and the replacement text, and §8 scope, and §7.1 labels (description, command first line, 80-byte cut inside a multi-byte rune).

Updated:
- `internal/hookcmd` SessionStart tests.
- `cmd/cmgo/hook_memory_exec_test.go`.
- `bench/hook-latency.py`: its sessionstart compact check looks for `<context_mode_state`.
- `tools_list_test.go`: 9 tool names. Descriptions total 3,248 B today (measured at `8df25c1`); with the 466-B description, about 3,714 B, under the test's 8,000-B cap.

No `ctx_resume` reference exists in the tree today (grep of `internal`, `testdata`).

## 10. Rollout

- No migration. Install with PRs 2a, 2b and 3, or after them. After `go install` and `cmgo install`, reconnect `/mcp` so `serve` registers `ctx_resume`.
- Revert path (Q65): if the resume proxies get worse within a week of use, revert this PR with `git revert`. No env switch keeps the old directive.
- `CLAUDE.md` (Architecture: SessionStart, MCP tools; Parity tests) and the ctx-search skill describe the block and `ctx_resume`. The plan asks the owner before editing `CLAUDE.md`.

## 11. Owner decisions (2026-12-05)

- **Q55.** Render from `session_events`, with no migration.
- **Q56.** Keep v2's sections only. Drop the directive's other sections and `AutoInjection`.
- **Q57.** `source sN: <label>` lines replace `indexed`, with weight 200.
- **Q58.** `ctx_resume {session?, seq?}`, with v2's texts and no recall units. It is the 9th tool.
- **Q59.** Port v2's scoring as it is, with no age decay.
- **Q60.** Only `compact` prints the block. No resume hint.
- **Q61.** Rule 1 covers every question. (Its rule 2 part was withdrawn by Q72.)
- **Q62.** Persisted files of at most 4 MiB. The plan measures; lower the cap if p50 is over 1 s. Measured 1.6 s at 4 MiB and a 1.05 s 10-run mean at 2 MiB, so the cap is 1 MiB (§7).
- **Q63.** Spike first. Done: `pr4-persisted-spike.md`.
- **Q64.** v2 goldens replace the TS memory goldens.
- **Q65.** Revert with `git revert`.
- **Q66.** `error #id: <first line>`, one line per first line, all errors open.
- **Q67.** The `more:` line uses `source:"session-events", scope:"session"`, and `ctx_search` honours that scope.
- **Q68.** The hook block uses `mcp__cmgo__` names. `ctx_resume` uses bare names.
- **Q69.** `edited <path> xN` from `file_edit` and `file_write` only.
- **Q70.** Persisted output uses the Bash compaction pipeline.

- **Q71.** Bash sources are labelled `bash:<intent, at most 80 B>#<tool_use_id>` (§7.1).
- **Q72.** Rule 2 (option echo) is not ported: it never fires on Claude Code.
- **Q73.** Prompt-shape `decision` events are not decision lines.
- **Q74.** The persisted pointer has no ` Verbatim:` re-run line.
- **Q75.** With no event and no source, `compact` prints no block.
