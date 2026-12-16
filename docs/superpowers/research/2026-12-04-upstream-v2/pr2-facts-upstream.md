# v2.2.7 upstream facts for PR2 (read-only)

Root: `src/core/` of the clone. Paths below are relative to it. Line numbers were read from the clone. The tool is named `ctx_batch` (not `ctx_batch_execute`) and `ctx_index` (not `ctx_fetch_and_index`) in v2 (`tools/registry.ts:40-50`).
Note: "T10" is not a tag used in v2 search code. The features you list are tagged `D-SEARCH-SMALL-1`, `D-SEARCH-LEAN-1`, `D-0027-LOSTBET-1` (DEVIATIONS.md rows 113, 114, 340). `D-M2-T10-*` in execute.ts is a different thing (exec spawn details).

## Q1 Reply bodies

### Q1a Fixed templates

Constants: `OUTPUT_CAP = 16384` (`contracts/constants.ts:15`), `EXEC_PREVIEW_BYTES = 4096` (:18), `SEARCH_PAGE_SIZE = 20` (:87), `SEARCH_REPLY_HITS = 5` (:90), `SNIPPET_MAX_BYTES = 800` (:91), `MAX_CHUNK_BYTES = 4096` (:86), `ECHO_MAX_BYTES = 256` (:566), `LABEL_PREVIEW_BYTES = 32` (:567), `LABEL_PAGE_BYTES = 8192` (:568), `EXEC_TIMEOUT_MS = 600000` (:130), `SOURCE_LABEL_MAX_CHARS = 80` (:192), `RETENTION_SIZE_CAP_BYTES = 524288000` (:173), `INDEX_WRITE_CHUNK = 1048576` (:24).

**ctx_execute** (`tools/execute.ts`)
- Head line, `summaryLine` (:114-116): `"exit " + exitCode + " · " + fullBytes + " B"` (middle dot U+00B7). `fullBytes` = UTF-8 bytes of `combined` (:141-142). `combined` = stdout + (stderr only when exit != 0) + (held-note when `r.held`).
- Echo block when `summary:true` (:118-120): `"```" + language + "\n" + code + "\n```"`.
- Hold note `BACKGROUND_HOLD_NOTE` (`constants.ts:194`): `note: the command ended while a background process still held its output; that process was stopped, so output it would write later does not exist.` Appended as `"\n" + note + "\n"` (execute.ts:141).
- Background reply `BACKGROUND_REPLY_PREFIX + pid` (`constants.ts:196`): `started in background, pid <pid>` (execute.ts:217).
- Cancel `CANCELLED_LINE` (`constants.ts:195`): `Cancelled.`
- Error lines are `ERROR_TEXT` templates (`contracts/errors.ts:14-35`), all one line, `isError:true`:
  - TIMEOUT `Timed out after <ms> ms. Fix: pass background: true.` (:16; execute.ts:221)
  - NO_RUNTIME `No <lang> runtime on PATH. Fix: install it or pick another language.` (:18)
  - OUTSIDE_ROOT `Path <p> is outside the project and the folders added to this session. Fix: use a path inside <root>, or add its folder to the session (Claude Code /add-dir, Codex --add-dir).` (:21)
  - SPAWN_FAILED `Failed to start the process: <detail>. Fix: check the command and PATH.` (:24); detail for no exit code = `<argv0> gave no exit code in <cwd>` (execute.ts:134-136)
  - UNKNOWN_FIELD `Unknown field "<f>". Fix: use "queries".` (:15)
- Preview/truncation path: `head + "\n" + picked.text + (more === null ? "" : "\n" + more)` (:167), then `capBytes(text, OUTPUT_CAP)` (:168).
- `more` line = `moreLine(intent, label)` (`index/select.ts:63-68`): `ctx_search({queries:[<JSON.stringify(intent)>], source:<JSON.stringify(label)>})`. If `bytes(intent) > 256` the query is `...` (the `[...]` form).
- Source label (:122-127): first 80 code points of `"ctx_execute:" + firstLineOfCode`.
- isError rule (:140): `exitCode !== 0 && !(language==="shell" && exitCode===1 && stderr.length===0)`.

**ctx_batch** (`tools/batch.ts`)
- Footer (:256): `"more: ctx_search({queries:[...], source:" + JSON.stringify(label) + "})"`. Lowercase `more:`, literal `[...]`.
- Label (:249-250): `"ctx_batch:" + ctx.turn + ":" + serial`, serial from `nextLabelSerial` (`store/fts.ts:357-362`, MAX+1 over this session's labels with that prefix).
- Exit line (:254): `"exit " + last.exitCode`, only when the last command ran and exit is non-zero. Not emitted for 0 or null.
- Per-query block head (:200): `"## " + q`, or `"## query " + (qi+1)` when `bytes(q) > 256`.
- Zero/other body lines (:215-216): `No hits.` / `No new section.`
- Cut notice (:263): `Indexed <indexed> of <total> B.`; with a cause: `<cause> <cut>` (:267). Cause = the stop error line, `Cancelled.`, or the TIMEOUT line.
- Command marker `"$ " + cmd + "\n"` heads each block (:35, :77-79). It is indexed but stripped from the displayed first chunk (`shown`, :119-129).
- Stopped-command block = marker + error line (`stoppedAt` :81-83).
- Final join: `lines.join("\n")` where lines = `[exitLine?, notice?, ...sections, footer?]` (:283), then `capBytes(..., OUTPUT_CAP)` (:285).

**ctx_search** (`tools/search.ts`): see Q5 for the full list. Zero-hit, card, error, paging and timeline templates are all in that file.

### Q1b What depends on chunking / selection / ranking

| Piece | Depends on | Decided by |
|---|---|---|
| ctx_execute preview (output > 16 KB or intent given) | chunk boundaries + BM25 vs `intent` | `chunkText(.., "text")` (`index/chunk.ts:26`), `selectChunks`/`select` (`index/select.ts:19, 37-61`), `rankTexts` (`store/fts.ts:616`) |
| ctx_execute `more` line presence | whether any chunk was skipped for budget (`skipped`, select.ts:46-55) | `select` |
| ctx_execute budget | `(fits ? 16384 : 4096) - bytes(head) - 2 - bytes(moreLine)` (execute.ts:158) | `finish` |
| ctx_batch own-output chunks shown | chunks, `ftsQuery` ranking (own sources first, `SEARCH_PAGE_SIZE` hits, whole-session fallback) | `chunkText` (batch.ts:135), `ftsQuery` (`store/fts.ts:364`), `answer` (batch.ts:191-220) |
| ctx_batch "unseen" inline printing vs footer | which chunks were hit by queries | `answer` + handler (batch.ts:275-279) |
| ctx_batch share per query | `floor((OUTPUT_CAP - fixed) / queries.length)` (:270) | handler |
| ctx_search hit lines, order, snippets | FTS5 porter + trigram, RRF, tier sort | `ftsQuery` (fts.ts:364-438), `porterRankSql` (:72), `highlight`/`snippet.ts` |
| ctx_search `full` flag (lean hits) | chunk holds every query word (`full` col of PORTER_MATCH) | fts.ts PORTER_MATCH `:all` |
| ctx_search `#ord` | chunk ordinal | chunker |
| `More:` offsets | counts of content hits shown | `relevance` (search.ts:271-375) |
| source card `N chunk(s)` | chunk_count | chunker |

Selection tie-break, `select` (select.ts:43): `scores[b] - scores[a] || chunks[b].ord - chunks[a].ord` (equal score -> later chunk first). Picked chunks re-sorted by ord and joined with `"\n"` (:57-58). Cost per chunk = `chunk.bytes + (picked.length>0 ? 1 : 0)` (:48). A chunk that does not fit is skipped and smaller ones may still fit (:49-52).
With empty intent, `rankTexts` returns all-zero scores (fts.ts:619-620 `match === ""`). So selection is then deterministic from chunk boundaries only: no BM25 involved, newest chunks first until budget, shown in reading order. It still depends on the chunker.

### Q1c ctx_execute, output fits and no intent

Code (`execute.ts:139-153`):
```
const isError = exitCode !== 0 && !(input.language === "shell" && exitCode === SOFT_EXIT && r.stderr.length === 0);
const combined = r.stdout.toString("utf8") + (exitCode !== 0 ? r.stderr.toString("utf8") : "") + (r.held === true ? "\n" + BACKGROUND_HOLD_NOTE + "\n" : "");
const fullBytes = Buffer.byteLength(combined, "utf8");
const head = summaryLine(exitCode, fullBytes);
const intent = input.intent ?? "";
const bare = exitCode === 0 && input.summary !== true && combined !== "";
const direct = (bare ? "" : head + "\n") + (input.summary === true ? echoBlock(input.language, input.code) + "\n" : "") + combined;
const fits = Buffer.byteLength(head + "\n" + (input.summary === true ? echoBlock(input.language, input.code) + "\n" : "") + combined, "utf8") <= OUTPUT_CAP;
if (intent === "" && fits) { return { text: direct, isError, sandboxBytes: fullBytes, journal }; }
```
- Exit 0, non-empty output, no `summary`: reply is exactly the raw stdout (D-EXEC-BARE-1). No head, no decoration.
- Exit 0, empty output: reply is `exit 0 · 0 B\n` (head + "\n" + empty). Note the trailing newline.
- Exit != 0 (any, incl. soft exit 1): `exit N · B B\n` + stdout + stderr (the `bare` flag is false, so the head always shows). Soft exit is only `isError:false`, still has the head.
- `summary:true`: head + echo block + output.
- The `fits` test counts the head and echo even when `bare` drops them. So an output of 16384 - 1 - len(head) < size <= 16384 on exit 0 goes down the index path although the bare reply would fit. Edge case to byte-compare.
- stdout/stderr are decoded `toString("utf8")` (invalid bytes become U+FFFD).

### Q1d Ranking- and chunking-independent paths

Yes, these do not depend on ranking or chunking:
1. ctx_execute fits-and-no-intent path (Q1c), all exit codes. Fully a function of stdout/stderr/exit code/summary/code/language.
2. ctx_execute error and control lines (timeout, cancelled, no runtime, spawn failed, outside root, background pid, unknown field).
3. ctx_search zero-hit lines, `invalid(...)` lines, unknown-source lines, source card (uses stored `chunk_count`, so chunker-dependent only in the count; with `chunks=1` e.g. a small source it is the same), `No more hits past offset N ...`.
4. ctx_search ordered read (`queries:[""]` on a source, search.ts:401-430): head line + stored text bytes from offset + `More:` line. The text is `sourceText` = chunk bodies joined by their stored form, so it equals the source text when chunks are spans of the input (`sourceText` search.ts:389-398 re-inserts `\n\n` only after a chunk that does not end with `\n` and is under 4093 bytes). Page boundaries do not depend on chunk boundaries beyond that join rule. It does depend on the chunker only through that gap rule. A Go chunker that keeps the same "chunks are spans, blank-line gap dropped between blocks" property gives the same bytes; one that stores the text whole does not need the rule. Not determined: the exact normalization in `normalize` (chunk.ts:86) relative to the Go one.
5. ctx_batch with zero queries is impossible (`queries` min 1). Its exit-line/notice/footer lines are fixed, but the body is query-dependent.
6. ctx_search timeline (`sort:"timeline"`): ordered by timestamp/seq/source id (`timelineOrder`, fts.ts:~525), content row shows the first line of chunk 0. No BM25. Depends on the first chunk only.

## Q2 Source handles `sN`

- Allocation: `sourceHandle(id) = "s" + id.toString(36)` (`store/fts.ts:644-646`); `SOURCE_ID_PREFIX = "s"` (:641). `id` = `sources.id INTEGER PRIMARY KEY AUTOINCREMENT` (`store/schema.ts:52`), never reused (comment fts.ts:638-639). So handles are `s1`..`s9`, `sa`..`sz`, `s10`... (base 36), not a per-session counter. The DB is one SQLite file per project (`DB_FILE_NAME = "context.db"`, constants.ts:176, under `<configDir>/projects/<projectKey>/`), so the counter is per-project (per DB file). `sources` has no project_key column (schema.ts:51-63; later added `unit_lo`, `unit_hi` :146-147).
- Inverse `parseSourceHandle` (fts.ts:649-658): must start with `s`, 1..10 base-36 digits (`SOURCE_HANDLE_MAX_DIGITS = 10`, constants.ts:127), value > 0, and canonical (`sourceHandle(n) === s`, so no leading zeros).
- `ftsInsert`/`reserveSource` INSERT returns `id` (fts.ts:104-133). The hook can reserve the source row alone first (D-CR3-HANDLE-2) so the handle exists before chunks are written; when the write is spooled (busy lock) there is no id and the handle is the label (dispatch.ts:~565 `const handle = sourceId === null ? label : sourceHandle(sourceId)`).
- When is the handle shown: a long label (> 256 bytes) is shown as handle + preview (`shownLabel`, fts.ts:799-802: `s<id> [label (17,006 B): <first 32 bytes>…]`). Short labels are shown as themselves. Replace-path handle uses the handle always.

`source` argument resolution
- ctx_search (search.ts:507-513): `pickSource(db, given, true, {scope, sessionId, worktree})` (fts.ts:735-741). Skipped when `given === "decision"` (`DECISION_SOURCE = "decision"`, constants.ts:539) or blank (a blank/whitespace `source` is removed first, :499-502).
  Order inside `pickIn` (fts.ts:706-733), run in the asked scope first and then over every row (:735-741 `scope !== "project"` then EVERY_ROW):
  1. stored label (exact; also forward-slash form of a backslash path, `storedLabel` :681-686) -> newest row id with that label (`ORDER BY id DESC LIMIT 1`). `via:"label"`. If the same text is also a valid handle of another source with a different label, `other` is set and a collision note line is printed (`collisionLine` :744-748).
  2. handle `s<base36>` of a row in scope -> its label. `via:"handle"`.
  3. suffix form: a label that is `<given>#<rest>` (newest first; only when the last `#` is at `given.length`). `via:"suffix"`.
  4. none -> the argument as given, `id: null`.
  The handler then replaces `input.source` with `pick.label`, so FTS filters by exact `s.label = :source` (fts.ts PORTER_MATCH, LIST).
- ctx_purge (`tools/purge.ts:52-57`): `pickSource(db, input.source, false)` (no suffix form, scope = every row), then deletes all chunk rows and all `sources` rows with that label: `deleteChunkRows(raw, {label}) + DELETE FROM sources WHERE label = ?`. So purging by handle `s5` deletes every source with s5's label (not only s5), and a label wins over a handle of the same spelling.

Handle-line template (hooks, large Bash/tool output replaced)
- `REPLACE_HANDLE_LINE(intent, handle, bytes, prefix = "", asked = "")` (`contracts/constants.ts:56-60`):
```
const queries = asked === "" ? [intent] : [intent, asked];
const source = JSON.stringify(handle);
return prefix + "ctx_search({queries:[" + queries.map((q) => JSON.stringify(q)).join(",") + "], source:" + source + "}) (" + bytes + " B); queries:[\"\"] is in order.";
```
  Example: `ctx_search({queries:["ls -la"], source:"s5"}) (17006 B); queries:[""] is in order.` `prefix` = host tool-name prefix (`row.toolNamePrefix`, empty for Claude Code is not verified; not determined). `bytes` = `result.bytes` of the tool output (plain decimal, no digit grouping here). `asked` = up to `HANDLE_PROMPT_WORDS = 3` prompt words that the output holds (constants.ts:85; `askedWords` in dispatch.ts, body not read).
- Assembly (dispatch.ts:578-598): `handleLine = REPLACE_HANDLE_LINE(intent, handle, result.bytes, row.toolNamePrefix, askedWords(...))` (:581-582); `budget = replaceBudget(handleLine, moreLine(intent, label))` = `max(0, 96 + bytes("\n"+more) - 1 - bytes(handleLine))` (:727-729; `REPLACE_RETURN_BYTES = 96`, constants.ts:43); pointer = handleLine + optional search.mjs twin + optional persisted-file line (:586-589); output = `replaceOutput(body, pointer)` = `body === "" ? handleLine : body + "\n" + handleLine` (:721-723). Where no `more`, the selected text is returned alone without the handle line (:598).
- Intent for the query (dispatch.ts:~548-552): first non-blank of `description`, `command`, `file_path`, `pattern`, `url`, `READ_PATH_KEYS` values, `i`, tool name.
- Subagent variant (no ctx tools): `"The full output (" + bytes + " B) is stored as " + handle + "; above is the best-matching part." + (read ? " Read the file with offset and limit for other lines." : "")` (constants.ts:64-67).
- Hook source label (`mainLabel`, dispatch.ts:771-777): `(canonicalName + ":" + firstLineOfCommandOrPath).slice(0, 80) + "#" + (callId ?? turn)`. Source kind `content`. Hook chunks use `chunkText(text, "text", REPLACE_CHUNK_BYTES = 48)` (dispatch.ts:~548; constants.ts:46) — a different chunk size than tools (4096).

What needs the ordered read: only the `queries:[""]` part of the handle line. Everything else (the query-by-intent search, the selection of 96 bytes) is ranking/chunking-dependent. The handle line itself is a fixed template and byte-comparable given same handle, intent, byte count and `asked`.

Ordered read (`orderedRead`, search.ts:401-430, trigger in `relevance` :294-298)
- Trigger: `source` names a stored source AND every query is on the "H9 path": no query word of it matches anything in that source (`page()` :156-170 counts `h9.n++` when `ftsQuery` with that `source` gives no hit at offset 0). A blank query `""` has no terms, so `ftsQuery` returns `[]` (fts.ts:371-372) -> H9. Any query with a matching word keeps the ranked reply.
  `orderedRead` returns null (falls back to `ftsListSource` listing by position, :299-302) when `pick.id === null`, source is `decision`, the source is not in scope, or its text is empty.
- Text = `sourceText(db,id)` (:389-398): chunk bodies ordered by `CAST(ord AS INTEGER)`; join with `""`, except `"\n\n"` after a chunk that does not end in `\n` and has `< MAX_CHUNK_BYTES - 3 = 4093` bytes and is not the last one.
- Offset = byte offset in that UTF-8 text, `input.offset ?? 0`, clamped to total, advanced past UTF-8 continuation bytes (`(b & 0xc0) === 0x80`) (:411-412).
- `start >= total` -> `No more text past offset <start> in source <name> (<total> B).` (:413).
- Head (:415): `"Source " + name + " in order, bytes " + start + "-" + end + " of " + total + ":" + note` where `note = nm.note === null ? "" : " " + nm.note`; `name = isLongLabel ? shownLabel(label,id) : JSON.stringify(label)` (:410).
- More line (:416): `"More: " + callText([""], scope, nm.arg, "offset:" + end)` -> `More: ctx_search({queries:[""], scope:"worktree", source:"s5", offset:<end>})`.
  `callText` (:136-139): `"ctx_search({queries:" + JSON.stringify(queries) + ", scope:" + JSON.stringify(scope) + (source? ", source:"+JSON.stringify(source) : "") + (cursor? ", "+cursor : "") + "})"`. `nm.arg` = handle for a long label, else what the user typed.
- Page size: the reply fits OUTPUT_CAP (16384) in total. If `bytes(headOf(total)) + 1 + (total - start) > 16384`: `end = start + 16384 - bytes(headOf(total)) - 1 - bytes(moreOf(total)) - 1` (:419); `end` backs up over continuation bytes (:420); then if the last `\n` before `end` is at `nl >= start` and `nl + 1 > end - 512` (`ORDERED_LINE_BACK = 512`, :383), `end = nl + 1` (:421-422). Otherwise `end = total`.
  So page length depends on head length (digits of start/end/total, the label) and the More line length; both measured with `total` as the worst case for `end`.
- Reply (:429): `headOf(end) + "\n" + text + (end < total ? "\n" + moreOf(end) : "")`. `text` = bytes [start, end) decoded as UTF-8. Whole reply passes through `reply()` = `capBytes(text, OUTPUT_CAP)` (:43-45).
- Side effect (not in reply): if `end * 2 >= total` and the label has a bet key, a lost-bet mark is written to `meta` after the read-only pass (:427-428, `recordLostBet` :537-548). Reply unchanged.

## Q3 project/resolve.ts

- It does NOT run git for the project key or worktree. `gitDirs` (resolve.ts:79-92) reads `.git` directly, "same answers as `git rev-parse --git-common-dir --show-toplevel`" (:70-74).
- It DOES spawn `git worktree list --porcelain` (`git()`, :140-146, `child_process.spawnSync("git", args, {shell:false})`) but only lazily, on the first read of `containmentRoot` (:197-200, `containmentRootOf` :153-159), never for projectKey/worktree. A non-git dir skips it (`plain`).

Algorithm (`resolveProject`, :162-204)
1. Input: `agent`, `src = {env, argv, cwd, piCwd}`. For `claude-code` (`sourceOf` :28-31): `dir = present(env.CLAUDE_PROJECT_DIR) ?? present(src.cwd) ?? process.cwd()` (:55-57; `present` treats `""` as absent). Other hosts differ (:58-66). `dir === undefined` -> `NO_PROJECT` (:165).
2. `gitDirs(dir)` (:79-92): `cur = nearestRealDir(dir)`.
   - `nearestRealDir` (:97-109): `realpathSync.native(d)` of `resolve(dir)` for an absolute dir. On failure and absolute: walk up `dirname(d)` until one exists (missing-cwd walk-up, D-1409-MISSING-CWD-1). Relative dir that does not exist, or no existing ancestor -> `NO_GIT_DIR` (`No git repository at <path>. Fix: run context-mode inside a git repository.`). A relative dir that exists is realpath'd as is.
   - Loop up from `cur`: `gitDir = gitDirAt(join(cur, ".git"))` (:83).
     - `gitDirAt` (:112-126): if `.git` is a directory -> it is the gitdir; else read first line (trimmed, `firstLine` :128-138), it must start with `"gitdir: "` (`GITDIR_FILE_PREFIX`, constants.ts:181) and the gitdir = `resolve(dirname(dotGit), rest)`. Valid only if `<gitdir>/HEAD` exists (`GIT_HEAD_FILE`); else null (keep walking up).
     - On success: `common = firstLine(<gitDir>/commondir)`; `commonDir = realpathSync.native(common === null ? gitDir : resolve(gitDir, common))` (:85-86); `worktree = cur`.
     - At filesystem root with none: `{commonDir: null, start}`.
3. Non-git (`commonDir === null`): project = `realpath(dir)` (`start`); `worktree = start`; `containmentRoot = start`, no git process (:171-173, 198).
4. Project key (:184-186): `sha256Hex(commonDir).slice(0, 16)` (`PROJECT_KEY_HEX_LEN = 16`, constants.ts:170; plain-JS SHA-256 in `project/sha256.ts`). Hash input = the realpath (native case) of the git common dir string, as UTF-8 (not lowercased, not `/.git`-trimmed). For a non-git dir the input is `realpath(dir)`. Note: the sha256 input encoding is not read (sha256.ts not opened): not determined whether it hashes UTF-8.
5. `projectDir = <resolveConfigDir(process.env)>/projects/<key>` (:190), DB = `<projectDir>/context.db` (:193-195). `resolveConfigDir` (`project/config-dir.ts`) not read: not determined.
6. Linked worktrees of one repo share `commonDir`, so they share a project key and DB; they differ in `worktree` (:173, = directory holding the `.git` entry).
7. `worktree` value stored per row = `project.worktree` = the realpath of the directory that contains `.git` (for a linked worktree its own checkout dir, for a submodule the submodule dir), or `realpath(dir)` for a non-git dir. Native realpath case is kept (not lowercased).
8. `containmentRoot` (git only; spawns git): `commonRoot([dirname(repoDir), ...registered worktrees])` where `repoDir = basename(commonDir) === ".git" ? dirname(commonDir) : commonDir` (:153-159).

Per-row columns (store/schema.ts)
- `sources`: `session_id TEXT NOT NULL`, `worktree TEXT NOT NULL`, `agent TEXT NOT NULL` (:52-63).
- `chunks` (FTS5, v3 rebuild adds `title`): `source_id, session_id, worktree, agent, ord` UNINDEXED + `body, title` (:92-101). Session/worktree are denormalized onto every chunk row. `chunks_tri` (trigram, contentless) has only `body, title` and shares rowid with `chunks` (:113-119).
- `events` (journal): `session_id, worktree, agent, ...` (:29-47).
- No `project_key` column: the project is the DB file itself.

Scope filters (`store/fts.ts` PORTER_MATCH :57-70, TRI_RANK, COUNT_SOURCES search.ts:33-37)
- `session`: `chunks.session_id = :session_id` (the MCP server's session id: `CLAUDE_CODE_SESSION_ID` on claude-code, `HOST_SESSION_ENV` constants.ts:211; else `mcp:<serverId>`).
- `worktree` (default, search.ts:503 `input.scope ?? "worktree"`): `chunks.worktree = :worktree`.
- `project`: no filter (every row of the project DB) and uses RRF ranking of (BM25, recency) instead of BM25 alone (`PORTER_RANK_PROJECT` :80-87 with `RRF_K = 60`, constants.ts:~122).
- All scopes: ordering tier `(session_id = :session) DESC, (worktree = :worktree) DESC` first, then `full DESC`, then score (fts.ts:~78, JS re-sort :388-390).
- Source-count in zero-hit text uses the same scope on `sources` (search.ts:33-37).

## Q4 Schemas and validation

All schemas `zod/v4`, `.strict()` with `{ error: unknownField }`. `unknownField` (search.ts:19-21) returns the UNKNOWN_FIELD line only for `unrecognized_keys`.

- ctx_search (search.ts:23-30):
```
queries: z.array(z.string()),              // may be empty; no min/max length
scope: z.enum(["session","worktree","project"]).optional(),   // default "worktree" applied in handler :503
source: z.string().optional(),             // blank/whitespace -> treated as absent (:499-502)
offset: z.number().int().nonnegative().optional(),
sort: z.enum(["relevance","timeline"]).optional(),            // default "relevance" (:489)
after: z.number().int().nonnegative().optional(),
```
  Handler rules (:488-496): `sort:"timeline"` with non-zero `offset` -> `Invalid argument offset. Fix: drop offset; page a timeline with "after".` (isError). `sort:"relevance"` with non-zero `after` -> `Invalid argument after. Fix: drop after, or pass sort:"timeline".` (isError). Both use `INVALID_ARGS` `Invalid argument <field>. Fix: <action>.` (errors.ts:22). `offset:0`/`after:0` allowed. No max on offset/after. `source:"decision"` lists decisions (constants.ts:539).
- ctx_execute (execute.ts:33-41):
```
language: z.enum(EXEC_LANGUAGES).or(z.string()),   // EXEC_LANGUAGES = shell, powershell, javascript, typescript, python (constants.ts:187); any string accepted, runtime found on PATH
code: z.string().min(1),
file: z.string().optional(),
intent: z.string().optional(),
timeoutMs: z.number().int().positive().max(EXEC_TIMEOUT_MS).optional(),  // max 600000, default 600000
background: z.boolean().optional(),
summary: z.boolean().optional(),
```
- ctx_batch (batch.ts:25-28):
```
commands: z.array(z.string().min(1)).min(1),
queries: z.array(z.string().min(1)).min(1),
```
- ctx_purge (purge.ts:24-28): `session: string?, source: string?, project: boolean?`; exactly one scope else `ctx_purge: pick one scope — session, source, or project.` / `ctx_purge: pick only one scope — session, source, or project.` (constants.ts:531-532).

Strict-schema error line format
- Per-tool handler step 1 (execute.ts:82-86 `schemaLine`; batch.ts:231-234; search uses the registry path): unrecognized key -> `Unknown field "<f>". Fix: use "queries".` (errors.ts:15; `<f>` = the first unknown key). Other issues -> the raw zod `issue.message`.
- Registry `invalidCallLine` (registry.ts:130-147), returned by `checkCall` (:151-154) for every tool when the schema fails:
```
return tool.name + ": " + detail + ". Correct call: " + (onlyMissing ? correctedCall(tool, given) : callExample(tool));
```
  - `detail` = up to the first 3 issues, joined by `"; "`. Each: `(path.length === 0 ? "" : path.join(".") + ": ") + (onlyMissing ? "missing" : issue.message)`, newlines replaced by spaces, trimmed, trailing `.` stripped (:138-144). `detail` = `Invalid arguments` when no issues (:145).
  - `onlyMissing` is true when every issue is a top-level field the caller left out (:134-137); then the message is the word `missing`, and the corrected call is `tool.name + "({" + key:JSON.stringify(value) ... + "})"` built from the example plus the caller's valid args, up to `CORRECTED_CALL_CAP = 300` chars, else the example (:112-127).
  - `callExample` = the first backtick span in the tool description `.md` (`src/prompt/tools/<tool>.md`, e.g. `ctx_search.md`), else `<name>({})` (:69-73). The description files were not read: the example text is not determined.
  - So an unknown key through `invalidCallLine` gives: `ctx_search: Unknown field "foo". Fix: use "queries". Correct call: <example>`. The trailing-dot strip removes only the final `.` of the message, which is the one after `"queries"`; the message's inner `. Fix:` stays, so the line shows `Fix: use "queries"` followed by the joiner `. Correct call:`.
- Where `checkCall` is called from the MCP server entry was not located (grep for callers outside registry.ts returned nothing readable): not determined whether the MCP SDK validation or `checkCall` runs first. Both produce the UNKNOWN_FIELD text for unknown keys (schema-level `error` fn).

## Q5 Search reply formats

All `reply()` = `capBytes(text, 16384)` (search.ts:43-45). Names below come from `shownLabel(label, id)` (fts.ts:799-802): the label itself, or for labels over 256 bytes `s<base36id> [label (<N with commas> B): <first 32 bytes>…]`.

Base format (relevance, `relevance()` search.ts:271-375)
- Query block head (:329): `"Query " + JSON.stringify(q) + ":"`
- Hit line (:344): `shownLabel(hit.label, hit.sourceId) + " #" + hit.ord + ": " + hit.snippet`. `snippet` = `highlight(body, q, 800)` (code fences up to 2048, `SNIPPET_CODE_MAX_BYTES`), see `store/snippet.ts` (not read in detail: snippet algorithm is chunk+term dependent).
- Paging line (:309-310, :373): `"More: " + callText(qs, scope, nm.arg, "offset:" + pos)` -> `More: ctx_search({queries:["q"], scope:"worktree", source:"x", offset:5})`. `source` part only when `source` was given. Note `queries` of a `More:` is the JSON array of the queries that stop at this cursor.
- Zero hits (`zeroHits` :65-82): `No hits in scope "<scope>" across <n> source(s).` where `n` = count of `sources` rows in scope (optionally filtered by `label = source`) + memory files in scope (:67-69, COUNT_SOURCES :33-37). With `offset > 0`: `No more hits past offset <offset> in scope "<scope>" across <n> source(s).` (:75). When `source` was given but not found in this scope: head + `\n` + one of:
  - stored in another scope: `Source "<arg>" is stored in scope "<wider>": <callText(queries, wider, arg, "")> searches it.` (:79)
  - unknown: head + `\n` + `unknownSource` (isError:true): `Source "<given>" is not a stored source in scope "<scope>".` then either `\nctx_index stores one: ctx_index({content:"...", source:"<given>"}).` or `\nStored sources, newest first: <names joined ", ">[, ...]. ctx_search({queries:[], scope:"<scope>", sort:"timeline"}) lists them all.` (:92-104; 5 shown, `STORED_SOURCES_SHOWN`).
- Source card (queries empty + source resolves, :120-133): 
  `Source s<id>: label <N,NNN> B, <chunks> chunk(s), <N,NNN> B of <kind>.` / `Label:` / `<label page, 8192 B>` and optionally `More: ctx_search({queries:[], scope:"..", source:"..", offset:<next>})` (kind = path/content/url).
- Collision note (fts.ts:744-748): `Source "<value>": used the label <label> (s<id>); handle s<other> is <label2>, search it with source:"<label2>".` (long label: `, search it by its full label.`).
- Memory-file notes (D-MEMORY-SOURCE-1, :520-521, :527-528): `Source "<given>": searched the indexed source <name> and the memory file <label>.` and `Memory file <label> is in scope "worktree": <call> searches it.` Memory hits use label prefix `memory ` (constants.ts:88).
- JSON-rows reply (D-M2-JSON-3, :172-216): `<N> objects {<keys>}` then per query `Query "q":`, `<name> [<i>]: <row>` lines, and `More: ...offset:<n+5>` (5 rows a page). Only for a `source` holding a JSON array of objects.
- Size cap per hit: `used + bytes(line) + 1 + reserve > OUTPUT_CAP` -> stop; `reserve` = room for one `More:` line per query (:313, :345-349).

D-SEARCH-SMALL-1 / D-SEARCH-LEAN-1 / lost-bet (the features you asked about)
- `Same as above:` (D-SEARCH-SMALL-1, :361-365): `"Same as above: " + [...again].map(([label, ords]) => label + " (chunk " + ords.join(",") + ")").join("; ")`. Printed after the hits of a query when hits were already shown for an earlier query of the call (key `sourceId:ord`, :338-342).
- Small-source share cap (D-SEARCH-SMALL-1, :218-232, :350-354): `SMALL_SOURCE_SHARE = 0.5`; a hit of a source that already has a new hit in this query is cut when `spent(source) + bytes(line) + 1 > sourceBytes * 0.5 * (qi + 1) / queries.length`; the cut hit and later ones stay behind a `More:` at `offset + count(hits, i)`. First new hit of a source in each query is always shown. `sourceBytes` = `sources.bytes_total` (SOURCE_BYTES :223).
- "`More:` only when a hit is behind it" (D-SEARCH-SMALL-1): `page(.., extra=1)` fetches one extra hit (:156-157, :367).
- Lean hits (D-SEARCH-LEAN-1, :234-243): `LEAN_HITS = 3`; if `hits[0].full` shows `min(3, size, n)` plus further `full` hits up to `size` (5), else the whole page (5). Grouped `More:` lines: queries that stop at one cursor share one line (:369-373, order by first appearance in `byPos` Map).
- Other D-SEARCH-REPLY-1: page size 5 for relevance (`SEARCH_REPLY_HITS`), 20 for the decision list (`pageSize` :148-150).
- Unified memory (D-UNIFIED-MEMORY-1, :245-265): `MEMORY_HITS = 2` memory hits merged into the first page. Not in your scope list but changes the base format when auto-memory files exist.
- Lost-bet marker (D-0027-LOSTBET-1): not part of the reply text. After an ordered read reaching >= 50% of the source, `meta` gets a lost-bet mark (`store/lost-bet.ts:18-24`, search.ts:427-428, :537-548) read only by the PostToolUse hook (dispatch.ts:~560 `isLostBet`). A Go port can skip it for byte-comparison of replies.
- Ordered read (D-1372-ORDERED-READ-1) is a separate feature from these three (Q2).

Timeline (`sort:"timeline"`, `timeline()` :442-476)
- Line (`timelineLine` :433-438): `"[" + new Date(r.ts).toISOString() + "] " + shownLabel(r.label, r.sourceId) + seq + " " + firstLine(r.text)`, with `seq = r.seq === null ? "" : " #" + r.seq` (journal rows only; content rows have no `#`).
- More line (:447-448, :474): `"more: " + callText(input.queries, scope, nm.arg, 'sort:"timeline", after:' + ts)`, lowercase `more:` (relevance uses `More:`).
- Page = `SEARCH_PAGE_SIZE = 20` rows, extended to the end of the last timestamp group; groups are added whole; reserve for the more line (:466-469). `after` = epoch-ms; rows with `ts <= after` are dropped (fts.ts:~535-540).
- Row order (`timelineOrder`, fts.ts ~525-536): ts asc; journal rows (seq asc) before content rows (source id asc) before memory rows (path asc).
- Empty timeline -> `zeroHits` (:445).

## Not determined
- Description `.md` files (call examples used by `invalidCallLine`), `askedWords`, `sha256Hex` input encoding, `resolveConfigDir`, `toolNamePrefix` for Claude Code, snippet algorithm details, `ftsQueryTimeline` full SQL, where the MCP server calls `checkCall`.
- `search.ts` was read via a persisted copy; its numeric prefixes (two numbers per line) were reduced to the file line numbers.
