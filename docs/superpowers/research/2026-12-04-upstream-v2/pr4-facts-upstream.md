# PR4 upstream facts (context-mode v2.2.7, TypeScript). Facts only.

Convention: `U:<path>:<line>` is relative to `src/` of the upstream clone. `D:` = path relative to clone root (docs, tests, plugins). P = `mcp__plugin_context-mode_context-mode__` (U:adapters/claude-code.ts:6), the Claude Code tool-name prefix.

## 0. Findings that change the picture (read first)

- PreCompact is NOT wired for Claude Code. The shipped hook file registers only PostToolUse, PostToolUseFailure, PreToolUse, SessionStart, UserPromptSubmit (D:plugins/claude-code/hooks/claude-code.json). The decoder accepts only `["SessionStart","UserPromptSubmit","PreToolUse","PostToolUse"]` (U:adapters/claude-code.ts:15), and `CLAUDE_EVENTS` has no PreCompact (U:adapters/table.ts:18). Only gemini, vscode, opencode map PreCompact (U:adapters/table.ts:52,77,110). ADR text: "Claude Code, Codex, Qwen, ZCode | computed inside SessionStart(compact). No PreCompact hook, no precomputing" (D:docs/architecture/adr/0009-compaction-and-memory.md:112) and "`PreCompact` never injects there" (same file:13). `preCompact()` (U:core/hooks/dispatch.ts:803-809) therefore never runs on claude-code.
- Claude Code is `compactDelivery: "sessionstart"`, `compactSummary: "none"` (U:adapters/table.ts:34). So the full state block is injected on SessionStart(source=compact). `compactSummary:"host"` (pointer-only) is a code path that no row uses: all 11 rows are "none" (U:adapters/table.ts:34,41,53,61,69,78,86,94,102,111,121). Reason recorded in ADR at D:docs/architecture/adr/0009-compaction-and-memory.md:110 (D-M7-CL-1).
- Claude Code never sets `ev.turn` (decode, U:adapters/claude-code.ts:157-178,245-267 has no turn). Every hook row is written with `turn: ev.turn ?? 0` = 0 (U:core/hooks/dispatch.ts:194,472), the compact block is rendered with `ev.turn ?? 0` = 0 (U:core/hooks/dispatch.ts:161). The MCP server sets `turn: metaNumber(meta, "turn") ?? 0` (U:entries/server.ts:357). With all turns 0, age = 0 and decay = 1000 for every candidate (see 1.5).
- There is no "last task" line. The summary lists only: `now:` (last user request), open errors, edited files, decisions, earlier requests, indexed sources (U:core/compaction/candidates.ts:17-24, render.ts:85-91). The words "last task and user request" appear only in the tool description (D:src/prompt/tools/ctx_resume.md, section 2).
- `ctx_resume` and the hook compact path call the same `renderState`, but ctx_resume passes `extras` (sources + line units) and NO prefix; the hook passes NO extras and the Claude Code prefix `P` (U:core/tools/resume.ts:63 vs U:core/hooks/dispatch.ts:161).
- AskUserQuestion is not in the shipped Claude Code PostToolUse matcher: `^(Bash|PowerShell|Read|Grep|WebFetch|Write|Edit|NotebookEdit|mcp__plugin_context-mode_context-mode__ctx_.*|mcp__.*)$` (D:plugins/claude-code/hooks/claude-code.json). Dispatch handles it when delivered (U:core/hooks/dispatch.ts:454), so decision rule 1 and rule 2 only fire if the host delivers that PostToolUse. Matcher is generated from nativeTools plus `ctx_.*` plus `mcp__.*` (U:core/contracts/constants.ts:820-822, types.ts:89); nativeTools for claude-code: shell Bash,PowerShell; read Read; grep Grep; webfetch WebFetch; edit Write,Edit,NotebookEdit (U:adapters/table.ts:19-21).

## 1. Post-compaction state block

### 1.1 Hook flow on Claude Code

Entry: `handleHook(agent, raw, env)` (U:core/hooks/dispatch.ts:65). Decode -> project -> `dispatch` -> `row.encode` (U:core/hooks/dispatch.ts:91-127). Fail-open: any failure gives the host's allow shape (exit 0).

SessionStart is decoded with `source` from `{startup, resume, clear, compact}`; any other source string leaves `ev.source` undefined (U:adapters/claude-code.ts:23,167).

`sessionStart()` (U:core/hooks/dispatch.ts:164-184), in order:
1. `source==="compact" && hasRecall(row)`: `markCompacted(db, sessionId)` writes meta `compacted:<sid>` = JSON `{"seq": <max events.seq of whole db>, "source": <max sources.id of whole db>}` (U:dispatch.ts:165,227-230; key prefix U:constants.ts:422). claude-code is in RECALL_ROWS (U:adapters/table.ts:152).
2. `source==="compact"`: `endLostBets` clears the session's `lostbet:` marks (U:dispatch.ts:166,812-818).
3. `source==="compact" && row.compactDelivery==="sessionstart"` (true for claude-code): `onceKey = "compact-state:" + lastSessionSeq(db, sid)` (COMPACT_STATE_KEY U:constants.ts:412; `lastSessionSeq` = `SELECT MAX(seq) FROM events WHERE session_id=?`, 0 if none, U:core/journal/read.ts:79-82). `shouldHint(db, sid, onceKey)` false -> `ALLOW` (empty stdout). Else decision `{kind:"hint", text: compactText(...), onceKey}` (U:dispatch.ts:167-175).
   - `shouldHint` writes meta row `hint:<sid>:<onceKey>` = "1" once; empty session id returns false and writes nothing (U:core/hooks/throttle.ts:8-16,32-38). So a duplicate SessionStart(compact) with no new journal row in between is silent; each compaction after new rows gets a new block.
4. `compactText` (U:dispatch.ts:159-162): `compactSummary==="host"` -> `prefixToolNames(COMPACT_POINTER_LINE, prefix)`; otherwise (claude-code) `renderState(readSessionEvents(db, ev.sessionId), ev.turn ?? 0, undefined, row.toolNamePrefix)`. `readSessionEvents` = `SELECT * FROM events WHERE session_id = ? ORDER BY seq ASC` (U:core/journal/read.ts:9-19). Empty session id gives [].
5. Non-compact sources (startup, resume, clear) fall through (U:dispatch.ts:176-183): `opencode-cache` branch not taken; `shouldHint(db, sid, "resume-hint")` false -> ALLOW; else hint text `RESUME_HINT` with `{prefix}` replaced by P (see 1.9). `startup`, `resume` and `clear` behave identically: no source-specific branch exists. The hint fires at most once per session id (marker `hint:<sid>:resume-hint`).

Encode (U:adapters/claude-code.ts:200-209): hint -> stdout `JSON.stringify({hookSpecificOutput:{hookEventName:"SessionStart", additionalContext:<text>}})`, exit 0. allow -> stdout "", exit 0.

PreCompact on claude-code: not delivered, see section 0. (`preCompact()` for other hosts: sets meta `pending_compact:<sid>`="1", `markCompacted` if hasRecall, `endLostBets`, returns ALLOW; U:dispatch.ts:803-809, constants.ts:414-415.)

### 1.2 Wrapper and constants (U:core/contracts/constants.ts)

| Name | Value | Line |
|---|---|---|
| STATE_BUDGET | 2048 (UTF-8 bytes, whole block) | 19 |
| RESUME_CAP | 2048 | 20 |
| POINTER_MIN | 640 | 22 |
| STATE_CLOSE_TAG | `</context_mode_state>` (21 B) | 23 |
| MAX_CANDIDATES | 85 per section | 101 |
| MAX_CANDIDATES_TOTAL | 340 | 102 |
| WEIGHT | `{ toolerr: 900, decision: 700, prompt: 500, edit: 400, index: 200 }` | 104 |
| DECAY_HALF_LIFE_TURNS | 4 | 105 |
| RATIO_SECTION_DECAY | 0.7 | 106 |
| MMR_RELEVANCE_WEIGHT / MMR_REDUNDANCY_WEIGHT | 0.7 / 0.3 | 108-109 |
| DECAY_X1000 | 128 entries, `round(1000*(0.25+0.75*2^(-age/4)))`; first 12: 1000,881,780,696,625,565,515,473,438,408,383,361; floor 250 from age 43 | 110-121 |
| DECAY_SCALE | 1000 | 450 |
| RECALL_UNIT_CANDIDATES | 64 | 433 |
| RECALL_BUDGET_BYTES / RECALL_MIN_SCORE / RECALL_MAX_ROWS | 2048 / 5 / 340 | 419-421 |
| COMPACT_POINTER_LINE (unused by claude-code) | `context-mode: earlier work of this session is in ctx_resume (state block) and ctx_search(scope:"session", sort:"timeline").` (123 B) | 123 |
| OUTPUT_CAP | 16384 | 15 |

Wrapper (U:core/compaction/render.ts:46): open tag `<context_mode_state session="<sessionId>" upto="<upto>">`. `sessionId` = session_id of the row with the highest seq; `upto` = that row's seq; empty rows give `session=""`, `upto="0"` (render.ts:39-42). Close tag is the last line. Lines are joined with `\n`, no trailing newline (render.ts:118).

### 1.3 Section order and exact line formats

Order (U:render.ts:87-91, comment 85-86): open tag; pinned `now:` line; then per section, seq ascending inside each: `open_errors`, `changed_files`, `decisions`, `earlier_requests`, `indexed_sources`; then (ctx_resume only) `source ...` lines and line units; then the `more:` line; then close tag.

Formats (U:core/compaction/candidates.ts):
- last request (pinned, line 60): `now: ` + firstLine(body). The newest `prompt` row of the session. Pinned = always taken first, never skipped.
- earlier requests (61-63): `asked #<seq>: ` + firstLine(body), every prompt row except the last.
- open errors (77-81): `error #<seq> <tool>: <key>` (`<tool>` is `row.tool ?? ""`), one per key, row = latest failing row of the key.
- changed files (90-94): `edited <path> x<editCount>`; one per path, row = latest edit row; count = number of edit rows for that path.
- decisions (105-107): `decided #<seq>: ` + firstLine(body); one per key; row = latest; count = rows of that key.
- indexed sources (110-112): `indexed <key>` (`key ?? ""`), one per `index` row, no dedup.
- `firstLine(body)` (30-36): first line that has text (leading blank lines skipped), `\r` replaced by a space; a body with no text gives "". Examples in test: body `fix it\r\nnow` gives `now: fix it ` (trailing space) (D:tests/0009-compaction-memory.test.mjs, test "line-formats-section-order-and-seq-order").
- `bytes` of a candidate = UTF-8 byte length of its text (the unpointered text) (candidates.ts:38-41).

Pointer (U:render.ts:26-28): if `c.bytes > POINTER_MIN` (strictly greater than 640) the line is `#<seq> (<c.bytes> B) <prefix>ctx_resume(seq:<seq>)`. `<c.bytes>` is the byte length of the full unpointered line text including its `now: `/`asked #n: `/`error #...` prefix. Test: `#9 (${bytes("now: " + body)} B) ctx_resume(seq:9)` (D:tests/0009-compaction-memory.test.mjs, "pinned-oversize-last-request-is-a-pointer-too"). No line is ever cut.

`more:` line (U:render.ts:30-32): `more: <prefix>ctx_search(queries:<JSON.stringify(queries)>, scope:"session")`. Empty form: `more: ctx_search(queries:[], scope:"session")` (45 B) or with P: 84 B. Always present.

Candidate queries (the `query` field): open error = key; changed file = path; decision = key; index = key; prompts = null (candidates.ts:9-15,60-63,80,92,106,112).

### 1.4 Candidate selection (U:candidates.ts:53-135)

- Rows of other sessions ignored; empty `sessionId` gives an empty set (54-55).
- Failing/resolved logic (open errors): consider rows with `kind` in `cmd|toolerr` and `key !== null` only (70). `ok===1` rows set `lastOk[key]=seq`. Other rows (ok != 1) are failures; keep the latest and count. A key is open unless `lastOk[key] > latestFailure.seq` (79). Rows with null key are never candidates.
- Edits: rows `kind==="edit"` with `path !== null`; latest row per path wins (86-89).
- Decisions: rows `kind==="decision"` with `body !== ""`; group key `r.key ?? r.body` (101-102).
- Per-section cap: keep the MAX_CANDIDATES=85 newest by seq (44-47,117-121). Not applied to `lastRequest`.
- Total cap (123-134): `total = rest.length + (lastRequest ? 1 : 0)`; if `> 340`, drop the `total-340` lowest seqs among the non-pinned candidates (dropped by seq value across all five sections).
- `make()` throws on an empty (0 B) line (40); a `kind==="cost"` row is never a candidate.

### 1.5 Scoring (U:core/compaction/score.ts)

`score = Math.round(WEIGHT[w] * DECAY_X1000[min(age,127)] * bonus / DECAY_SCALE)` (score.ts:1-2,23). `age = max(0, currentTurn - itemTurn)` (19). `bonus = 1 + floor(log2(max(1, repeatCount)))`, computed by halving (21-22). Section to weight: last_request and earlier_requests -> `prompt` 500; open_errors -> `toolerr` 900; changed_files -> `edit` 400; decisions -> `decision` 700; indexed_sources -> `index` 200 (27-41). `repeatCount`: errors = failure count, files = edit count, decisions = rows of key, prompts and index = 1. `itemTurn` = the candidate's row `turn`.
On claude-code every turn is 0 (section 0), so score = round(WEIGHT * 1000 * bonus / 1000) = WEIGHT * bonus. Recency therefore plays no role on this host; seq only breaks ties.

### 1.6 Selection under budget (U:render.ts:45-83)

- `emptyMoreBytes = bytes(moreLine([], prefix))`.
- `budget = STATE_BUDGET - (bytes(openTag) + 1 + emptyMoreBytes + 1 + bytes(STATE_CLOSE_TAG))` (48). Computed values (36-char session id): no prefix, upto 1..9999: 1904..1900 B; with P: 1865..1861 B. Empty store: block is 108 B.
- `used` starts at `bytes(pinnedLine)+1` if a last request exists (51). The pinned line is taken even if it alone exceeds the budget (it is then a pointer, so it is short).
- Lazy greedy: all non-pinned candidates in `remaining` (order: errors, files, decisions, earlier, indexed). Loop: pick the max of `ratio = score * 0.7^k / c.bytes` where `k` = lines already taken from that section and `c.bytes` = unpointered text bytes; tie -> higher seq (53-73). `lineBytes = bytes(lineOf(c, prefix)) + 1`; if `used + lineBytes <= budget` take (used += lineBytes, k[section]++), else push to `skipped`. A line that does not fit is skipped; smaller ones may still fit (76-82).
- Every non-taken candidate ends in `skipped`.
- Truncation order = ratio order; there is no per-section reserved space. Nothing is cut inside a line.
- `more:` queries (108-117): `skipped` sorted by seq ascending; skip `query===null` or already seen; stop (break) at the first query whose addition makes `bytes(moreLine([...queries, q])) - emptyMoreBytes > budget - used`; otherwise append. Result `queries` is JSON array of strings in seq order. Last request (query null) never appears there.
- Output = `lines.join("\n")` (118). Test asserts `<= STATE_BUDGET` (D:tests/0009-compaction-memory.test.mjs "10000-row-journal-fits-state-budget").

### 1.7 ctx_resume-only additions inside the same block (U:render.ts:12-16,93-106)

Not used by the hook path (extras undefined). After the journal lines, while they fit the remaining budget:
- each `extras.sources` line (`source <handle>: <label> (<bytes> B)`), skipped individually if `used + bytes + 1 > budget`;
- `pickUnits(extras.units, new Set(), budget - used)` (MMR, whole units); each unit is `unitLine(u)` = `@<handle> line <ord+1>:\n<body>` (U:core/compaction/recall.ts:21-23), pool filter `score >= RECALL_MIN_SCORE (5)`, MMR value `0.7*score/top - 0.3*maxJaccardWordOverlap`, cost `bytes(unitLine)+1`, skip if over budget (recall.ts:39-63).

### 1.8 Examples (no fixture holds a complete Claude Code hook output with prefix P)

From D:tests/0009-compaction-memory.test.mjs "line-formats-section-order-and-seq-order" (renderState(rows, 2), prefix ""):
```
<context_mode_state session="s1" upto="7">
now: fix it 
error #6 Bash: Bash:npm test
edited a.ts x1
edited b.ts x2
asked #1: first ask
indexed docs-a
more: ctx_search(queries:[], scope:"session")
</context_mode_state>
```
(rows: prompt "first ask\nmore text"; index key docs-a; edit b.ts, a.ts, b.ts; cmd Bash:npm test ok 0; prompt "fix it\r\nnow". Note the file lines are a.ts then b.ts: seq ascending of the latest row per path, a.ts latest seq 4, b.ts latest seq 5.)

Decision example, same file "decision-rows-rendered-in-fixed-order":
```
<context_mode_state session="s1" upto="4">
now: go
edited a.ts x1
decided #1: Q: deploy? → A: Yes
asked #3: first ask
more: ctx_search(queries:[], scope:"session")
</context_mode_state>
```
Real ctx_resume output (D:README.md:526-530): `<context_mode_state session="mcp:85e67fa2-28ef-45eb-9d5b-a967129b74c0" upto="2">` / `indexed how-it-works.md` / `source s1: how-it-works.md (11536 B)` / `more: ctx_search(queries:[], scope:"session")` / `</context_mode_state>`, "209 B".
Hook-form tool names: pointer `#<seq> (<N> B) mcp__plugin_context-mode_context-mode__ctx_resume(seq:<seq>)`, more line `more: mcp__plugin_context-mode_context-mode__ctx_search(queries:[...], scope:"session")` (derived from render.ts:27,31 and adapters/claude-code.ts:6; no fixture quotes it).

### 1.9 Resume hint (startup/resume/clear)

`RESUME_HINT = "This session may have run before. Call {prefix}ctx_resume for a summary of what happened."` (U:constants.ts:439), `{prefix}` = `TOOL_PREFIX_SLOT` (constants.ts:348) replaced by P via `withPrefix` (dispatch.ts:151-153,183). Result: `This session may have run before. Call mcp__plugin_context-mode_context-mode__ctx_resume for a summary of what happened.` = 120 B (bare form 81 B). Test: D:tests/prd10-hooks-runtime.test.mjs:140-145 (fires once, second call stdout "").

## 2. ctx_resume tool

- Description (D:src/prompt/tools/ctx_resume.md, 466 B, no trailing newline), verbatim:
  `Example: `ctx_resume({})`. Required: none.\nReturns a summary of up to 2 KB for this session: the last task and user request, files changed, open errors, and search terms for ctx_search. A large row is shown as a pointer line instead of its full text; call `ctx_resume(seq: N)` with that line's number to read the full row. Call it with no `seq` to get the state block on demand. Use it after the conversation was compacted or resumed, before you repeat earlier work.`
  (the file is two lines: line 1 is `Example: ...`, line 2 starts `Returns a summary`.) The example call is the first backtick span (U:core/tools/registry.ts:68-73).
- Schema (U:core/tools/resume.ts:24-29): `z.object({ session: z.string().optional(), seq: z.number().int().positive().optional() }).strict()`. Unknown key -> issue message `ctx_resume: unknown field — only session and seq are accepted.` (RESUME_UNKNOWN_FIELD_LINE, U:constants.ts:455). `seq:0` and `seq:1.5` fail (D:tests/0009-compaction-memory.test.mjs "tool-shape"). Registered with a pass-through validator; the real check is `checkCall` (U:entries/server.ts:55-65,363-368). A failed check reply is `isError:true` with text built by `invalidCallLine`: `ctx_resume: <detail>. Correct call: <example>` where detail = first up to 3 issues joined by `; `, each `<path>: <message>` (path omitted when empty), trailing dots stripped, newlines folded (U:registry.ts:129-146); example = `ctx_resume({})`. For an unknown key this gives `ctx_resume: ctx_resume: unknown field — only session and seq are accepted. Correct call: ctx_resume({})` (derived from the code, not quoted by a test).
- Annotations: `readOnly: true` -> `annotations: { readOnlyHint: true }` (U:core/tools/resume.ts:75, registry.ts:32, entries/server.ts:432); `alwaysLoad: false`.
- Session resolution (resume.ts:35-40): `given = input.session` if it is a non-blank string (a blank/whitespace string counts as absent, D-1353-RESUME-BLANK-1), else `ctx.sessionId`. `ctx.sessionId` = `sessionIdOf(meta, agent, env, serverId)`: `_meta.sessionId`; else host meta key (only zcode: `session_id`, U:constants.ts:214); else `env[HOST_SESSION_ENV[agent]]` (claude-code: `CLAUDE_CODE_SESSION_ID`, U:constants.ts:211); else `"mcp:" + serverId` (RUN_SESSION_PREFIX, U:constants.ts:208) (U:entries/server.ts:88-101). Session id "" -> error reply below. `session` input overrides ctx (test "session-input-overrides-context").
- Opens the project DB read-only; writes nothing (the server writes the one own-call row) (resume.ts:42,69; header comment 1-4).
- Reply texts (all `sandboxBytes: 0`):
  - no session: isError true, `ctx_resume: no session id — pass session or call from an active session.` (U:constants.ts:456)
  - `seq` given, no row or row of another session: isError true, `ctx_resume: no row at seq ${seq} for this session.` (U:constants.ts:457-459). Lookup: `SELECT * FROM events WHERE seq = ?`, then `row.session_id !== sessionId` -> same error (U:journal/read.ts:22-25; resume.ts:46-49).
  - `seq` given, found: isError false, text = `row.body` whole, never cut, may exceed OUTPUT_CAP (resume.ts:49; test "seq-whole-row-over-output-cap"). For `index` rows written by hooks the body is "" so the reply is "".
  - no `seq`, session has no rows: isError false, `ctx_resume: no journal rows for this session yet.` (U:constants.ts:460; resume.ts:55)
  - no `seq`, rows exist: isError false, the state block (resume.ts:53-67): `rows = readSessionEvents`, `turn = newest.turn` (last row), `sources = listSessionSources(db, sid, 85)` formatted `source <sourceHandle(id)>: <label> (<bytes> B)` (handle = `"s" + id.toString(36)`, U:store/fts.ts:644-646); source rows: `SELECT id, label, bytes_total FROM sources WHERE session_id=? ORDER BY id DESC LIMIT ?` (fts.ts:823-826); `units = queryUnits(db, sid, recallQueryText(lastPrompt), 64)` each with `label = sourceHandle(sourceId)`; `block = renderState(rows, newest.turn, {sources, units})` with prefix "" (bare tool names). Throws `ctx_resume: state block over RESUME_CAP (render bug).` if block bytes > 2048 (resume.ts:66).
- Size caps: block <= RESUME_CAP 2048 B; seq read uncapped.
- Other errors: handler throw -> `errorReply` (U:entries/server.ts:250-254).

## 3. The event journal

Table `events` (U:core/store/schema.ts:29-49): `seq INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL, worktree TEXT NOT NULL, agent TEXT NOT NULL, kind TEXT NOT NULL CHECK (kind IN ('prompt','edit','cmd','toolerr','index','cost','decision')), tool TEXT, key TEXT, path TEXT, ok INTEGER, exit_code INTEGER, bytes INTEGER, body TEXT, turn INTEGER NOT NULL, sandbox_bytes INTEGER NOT NULL DEFAULT 0, returned_bytes INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, accessed_at INTEGER NOT NULL`. Later migrations add `subagent`, `call_id` (U:core/journal/append.ts:7-10). Indexes: `(session_id, kind, seq)`, `(session_id, kind, key, seq)`; partial unique `idx_events_cost_session_turn ON events(session_id, turn) WHERE kind='cost'` (schema.ts:48-49; 86). Insert columns: U:journal/append.ts:7-11. `created_at`/`accessed_at` = `Date.now()` ms (append.ts:23,29). Type `JournalRow`: U:core/contracts/types.ts:48-55. `EventKind` union: types.ts:47.

Writers: hooks for host tools (U:dispatch.ts) and the server for its own `ctx_*` calls (`ownCallRow`, U:journal/append.ts:76-96). A PostToolUse hook for an own tool (canonical name starts `ctx_`) writes nothing (dispatch.ts:442-449).

The seven kinds (as used by compaction: prompt, edit, cmd, toolerr, index, decision; cost not used):

1. `prompt`: UserPromptSubmit hook. tool null, key null, path null, ok 1, exit_code null, `bytes = Buffer.byteLength(body)`, body = the full prompt text, turn `ev.turn ?? 0` (U:dispatch.ts:188-196). Written detached via `appendDetached`.
2. `edit`: PostToolUse of a tool whose canonical name is in `["Write","Edit"]` or in `row.nativeTools.edit` (claude-code: Write, Edit, NotebookEdit) and not an error (U:dispatch.ts:400-405; EDIT_TOOLS U:constants.ts:405). key null; path = first string of `tool_input.file_path` then `tool_input.path` (U:constants.ts:406, dispatch.ts:434-437); tool = canonical name; ok 1; body = whole output text; exit_code from `Exit code N` first line (dispatch.ts:419-432,471).
3. `cmd`: (a) hook: PostToolUse of a shell tool (canonical `Bash`, PowerShell mapped to Bash, U:adapters/claude-code.ts:258) not an error; key = `canonicalKey("Bash", command)` = `"Bash:" + command with whitespace outside quotes folded` (U:journal/append.ts:43-69); body = whole text; ok 1. (b) server: any own call that is not an error and gives no other kind: `ctx_execute` (key `canonicalKey("ctx_execute", code)`, path `input.file ?? null`, U:core/tools/execute.ts:196), `ctx_batch` (key `canonicalKey("ctx_batch", commands.join(LINE_SEP))`, path null, exit_code last command, U:core/tools/batch.ts:288), `ctx_search`/`ctx_stats`/etc. (default kind "cmd", key null, so never a candidate; append.ts:83-85). body = reply text; ok 1.
4. `toolerr`: (a) hook: PostToolUse with `result.isError` (tool_response `is_error===true`) or PostToolUseFailure (decode turns it into PostToolUse with `isError:true`, `text` = error string, `keep:true`, U:adapters/claude-code.ts:247-256; event name `PostToolUseFailure` U:adapters/claude-code.ts:18). key = `<canonicalName>:` + sorted-key JSON of `tool_input` (`stableJson`, U:dispatch.ts:407-416,467); ok 0. (b) server: own call with `reply.isError` becomes `toolerr`, key = `facts?.key ?? null`, ok 0 (append.ts:83-87). Own failing `ctx_execute` that carries journal facts has key `ctx_execute:<canonical code>`; errors without facts (invalid args, ctx_batch errors) have key null.
5. `index`: see 3.2.
6. `cost`: Usage event (OpenCode only), one per (session, turn) (U:dispatch.ts:826-831). Not relevant to claude-code.
7. `decision`: section 4.

### 3.1 How an error is "resolved"

Only a later row of the same session with `kind` `cmd` or `toolerr`, the same non-null `key`, and `ok===1` having a higher seq than the latest failing row of that key (U:candidates.ts:67-80). No other event (an Edit, a Read, a later different command) resolves an error. Consequences visible in the code:
- A hook `toolerr` key is `Bash:{"command":"..."}` (stable JSON) while a hook success is `cmd` key `Bash:<command>`; these differ, so a Claude Code Bash failure is not resolved by a later successful Bash of the same command. Hook `toolerr` rows are always ok 0, and no hook row with a toolerr-form key has ok 1, so hook toolerr rows stay open forever.
- A failing own `ctx_execute` (toolerr, key `ctx_execute:<code>`) is resolved by a later successful `ctx_execute` of the same code (cmd, ok 1, same key form).
- A clean Read/Grep/WebFetch hook call writes no row (`journalKind` returns null: "A25", dispatch.ts:404), so it cannot resolve anything.

### 3.2 `index` rows

- `ctx_index` success: `journal: { kind: "index", key: from, path: got.file ?? from, exit_code: null }`, tool `ctx_index`, ok 1, body = the reply text, sandbox_bytes = indexed bytes (U:core/tools/index.ts:178-183). `from` = the label shown (path, url or content label; for a folder, the folder label). Candidate line: `indexed <from>`.
- Hook replace of a clean call that has no journal kind of its own (Read, Grep, WebFetch, other MCP tool) and whose output the hook replaced: one `index` row with key = `path ?? canonicalName` (`path` = file_path/path input; else e.g. `Grep`, `WebFetch`, `mcp:<server>:<tool>`), body "", tool = canonical name (U:dispatch.ts:462-475, comment 456-461).
- Not written as `index` rows: `ctx_batch` (cmd row), `ctx_execute` (cmd row), Bash replace (the Bash call keeps kind `cmd`, `kind ?? (replaced ? "index" : null)` only applies when kind is null; dispatch.ts:463). A Bash/Edit/Write replace still creates a `sources` row (section 5.4) which ctx_resume lists as `source ...`, but no journal `index` row.

## 4. Decision capture (U:core/hooks/decision.ts, dispatch.ts:273-343)

Constants (U:constants.ts:538-544): `DECISION_SOURCE = "decision"`, `DECISION_USER_LABEL = "decision (user)"` (ctx_index renames a user label equal to `decision`), `DECISION_TOOL = "AskUserQuestion"`, `DECISION_ANSWERS_KEY = "answers"`, `DECISION_OPTION_KEY = "option"`, `DECISION_LABEL_JOIN = " | "`.

Rule 1 (PostToolUse of AskUserQuestion), `answerDecisions(responseText)` (decision.ts:36-51):
- `responseText` is the PostToolUse output text: for an object tool_response that is not Bash-shaped and has no text slot it is `JSON.stringify(resp)` (U:adapters/claude-code.ts:37-56); a string response is used as is.
- `JSON.parse` failure or non-object -> no rows (fail-safe).
- `answers` read from `parsed.answers`: either an object map `{ "<question>": label }` (Object.entries order) or an array `[{question, label}]` (entries with string `question`) (decision.ts:26-33).
- label: string as is; array -> only non-empty strings joined with ` | `; any other type -> "" (decision.ts:20-24). Empty question or empty label -> pair skipped.
- Row: `kind "decision"`, tool `AskUserQuestion`, key = question text, body = `Q: <question> → A: <label>` (the arrow is U+2192, with a space on each side), ok 1, exit_code null, path null, bytes = byte length of body, turn `ev.turn ?? 0` (decision.ts:48; dispatch.ts:315-321). No case folding, no trimming, "Other" has no special handling (the typed text is whatever the host puts in the label).
- Also indexed: `writeOrSpool(... {t:"src", id:null, src: sourceRowOf(project, sessionId, "decision"), text: body, max: MAX_CHUNK_BYTES (4096), units:false})` -> each decision inserts a NEW `sources` row (kind `content`, label `decision`) with the body chunked (`chunkText(text,"text",4096)`); there is no upsert by label (U:dispatch.ts:322, 797-799; U:core/store/fts.ts:18-21,115-132, spool.ts:88-92). A busy DB lock spools the op for the next hook write (D-1401-SPOOL-1).
- Rule 1 runs only for `tool.canonicalName === "AskUserQuestion"`, before the replace logic (dispatch.ts:454). See section 0 on the matcher.

Rule 2 (option echo):
- Store step, `askDetached` (dispatch.ts:328-343): if rule 1 gave no parts, `askOptionLabels(tool.input)` collects `tool_input.questions[].options[].label` (string and non-empty, in order, all questions) (decision.ts:54-63). If there are no labels and no parts: nothing. If labels exist: read the session's prompt rows; take the last; no prompt row -> nothing; else `metaSet(db, "decision:option:<sid>", JSON.stringify({seq: lastPrompt.seq, labels}))` (dispatch.ts:275-278,335-338). `seq` = journal seq of the latest prompt row at that time.
- Match step, `echoDetached` (dispatch.ts:296-311), run on every UserPromptSubmit, detached: if meta key absent do nothing; else `metaTake` (read and delete: one-shot, consumed even when it does not match), parse (`{seq:number, labels:string[]}`), `optionEchoDecision(prompt, labels, seq)`.
- `optionEchoDecision` (decision.ts:91-102): `fold(s) = s.trim().toLowerCase()`; `p = fold(prompt)`; `""` -> null; `label = labels.find(l => fold(l) === p)` (first match in order); none -> null. Plain string equality of the whole trimmed prompt against one label; no regex, no word list, no substring match. Multi-select does not apply (the prompt must equal one single option label). Row: key `option`, body `A: <label>\nref: #<seq>` where `<label>` keeps the offered label's original case, tool `AskUserQuestion`, ok 1; plus the same `decision` source chunk as rule 1.
- `listOptionLabels` (decision.ts:87-89, numbered/lettered list `1.`, `A)`) exists and is exported but nothing in `src/` calls it (grep: only its definition), so the "assistant's prior turn" list branch described in ADR (D:docs/architecture/adr/0009-compaction-and-memory.md:181) is not implemented in dispatch.
- The prompt itself is still written as its own `prompt` row; the decision row is extra (ADR line 186).

Rendering (U:candidates.ts:97-107): candidate per decision key `r.key ?? r.body` with body non-empty; line `decided #<seq>: ` + firstLine(body). Rule 2 rows all share key `option`, so only the latest rule-2 row is shown, and the `ref: #n` line is dropped from the line (it stays in the body, readable via `ctx_resume(seq:N)`). Rule 1 rows are one per question text (latest answer wins; repeat count raises the bonus). Weight 700 (constants.ts:104). Section sits after edited files and before earlier requests.

Search: `ctx_search source:"decision"` is a reserved label that lists journal decision rows (U:core/tools/search.ts:144-159; ADR D:docs/architecture/adr/0009-compaction-and-memory.md:189+).

## 5. Persisted Bash output (H5)

Input: Claude Code PostToolUse `tool_response` object for Bash may hold `persistedOutputPath` (string, non-empty) and `persistedOutputSize` (number) when output exceeds its inline limit; stdout then holds only the head. Adapter (U:adapters/claude-code.ts:146-153): `info.persistedPath = persistedOutputPath` only when `persistedOutputSize > info.bytes` (bytes of the head text read from stdout/stderr).

Read of the file, `wholeOutput` (U:dispatch.ts:743-758), called at dispatch.ts:451:
- No `persistedPath`: text = head.
- `hostToolResult(file, sessionId, env)` (dispatch.ts:731-741) must be true:
  1. `sessionId !== ""` and contains neither `path.sep` nor `/`.
  2. `projects = join(claudeDirOf(env, homeDirOf(env) ?? ""), "projects")`; `claudeDirOf` = `$CLAUDE_CONFIG_DIR` if set and non-empty, else `<home>/.claude` (U:core/project/config-dir.ts:131-134); home = `$HOME`, else `$USERPROFILE` on POSIX (config-dir.ts:19-26). `PROJECTS_DIR_NAME = "projects"` (constants.ts:175).
  3. `steps = relative(projects, resolve(file)).split(sep)` must have exactly 4 elements, none `".."`, none `""`; `steps[1] === sessionId`; `steps[2] === "tool-results"` (`CLAUDE_TOOL_RESULTS_DIR_NAME`, constants.ts:730). So the path is `<claude dir>/projects/<project dir name, any single component>/<session id>/tool-results/<one file name>`. The lexical check runs on `path.resolve(file)`, so `..` steps are folded before the comparison.
  4. `lstatSync(file)` (does not follow links): `st.isFile()` (a symlink is not a file, so it is refused) and `st.size <= PERSISTED_OUTPUT_MAX_BYTES` = `16 * 1024 * 1024` = 16777216 (constants.ts:731).
  5. `isInside(projects, file)` (U:core/project/contain.ts:23-34): `realpathSync.native` of both; every component of realpath(projects) equals the component at the same index of realpath(file); either failing to resolve -> false. Component compare, not string prefix.
- On pass: text = `readFileSync(path, "utf8")` and `file` = the path as given by the host (not the realpath). On a false check: `logHookError(env, "claude-code", "persisted-output", new Error("persisted output path is outside this session's tool-results dir or too large; kept the head"))` and text = head; the path is never named to the model. A throw (for example `lstat` of a missing file, read error) gives text = head with no log line.
- After this: `if (result.persistedPath !== undefined) result.bytes = Buffer.byteLength(text)` (dispatch.ts:453), so size decisions use the file text when read, else the head.

Replace flow, `postReplace` (U:dispatch.ts:498-595), order of early returns (each = ALLOW, output reaches model untouched):
1. `boundedRead(tool) || ompRangedRead(ev, tool)` (503): ranged-Read pass-through, then `rangedAfterBet` (504). `boundedRead` (639-641): `tool.canonicalName` in `RANGE_READ_TOOLS = ["Read","view"]` (constants.ts:37) AND any of `READ_RANGE_KEYS = ["offset","limit","view_range"]` (constants.ts:38) present in `tool_input` with a value that is neither `undefined` nor `null`. This test runs BEFORE the size test, so a ranged Read never gets a replace regardless of size. Value 0 counts as present. (ompRangedRead is for agent `omp` only.)
2. `result.bytes <= REPLACE_TRIGGER_BYTES` (4096) -> ALLOW (507).
3. ompSpillRead, ownRead (the agent's own instruction/skill files), `Skill` tool (`SKILL_LOAD_TOOLS`), `result.keep===true`, `!hasReplace(row)` (claude-code has replace: REPLACE_ROWS U:adapters/table.ts:135) (508-514).
4. Subagent branch (521-532) and main-session label (534).
5. Lost bet: `result.bytes <= 16384 && isLostBet(...)` -> ALLOW (555).
6. Plugin MCP call (`callId` starting `toolu_plugin_` and tool name starting `mcp__`) -> indexed but ALLOW (566).

What is indexed (U:dispatch.ts:543-563): the whole `text` (the file content when persisted) is chunked `chunkText(text, "text", REPLACE_CHUNK_BYTES=48)` (constants.ts:46) as a `sources` row `kind:"content"`, `session_id`, `worktree`, `agent`, label below, with line units (`units:true`). `result.bytes <= SYNC_INDEX_MAX_BYTES (65536)`: written synchronously; above: source row reserved now, chunks and units detached. Busy lock: spooled, handle falls back to the label.
Main-session label (`mainLabel`, 771-776): `(canonicalName + ":" + firstLineOf(str(input.command))).slice(0, 80)` + `"#"` + `callId ?? String(ev.turn ?? 0)`. `SOURCE_LABEL_MAX_CHARS = 80` (constants.ts:192). Code detail: `str(...) ?? str(file_path)` never falls through because `str` returns "" for non-strings, so a Read label is `Read:#<callId>`. Subagent label: `"subagent:" + canonicalName + ":" + (callId ?? turn)` (532). If `callId` is absent the decoder synthesizes `"h" + fnv1a32hex(name + "\0" + command-or-JSON(input) + "\0" + turn)` (U:adapters/claude-code.ts:262-265).
Handle: `sourceHandle(id)` = `"s" + id.toString(36)`, else the label when the id is unknown.

Journal row of the Bash call: kind `cmd`, `body` = the whole text read (file content when persisted), `bytes`/`sandbox_bytes` = `result.bytes`, `returned_bytes` = byte length of the replace output if the replace was encoded else `result.bytes` (dispatch.ts:462-487).

Returned replacement (main session, claude-code), `postReplace` 581-594:
- `intent` = first non-blank of `description, command, file_path, pattern, url, <READ_PATH_KEYS values: file_path, absolute_path, path, filePath>, i, tool.name`, else canonicalName (540-542).
- `handleLine = REPLACE_HANDLE_LINE(intent, handle, result.bytes, prefix P, askedWords(intent, prompt, text))` (U:constants.ts:56-60) =
  `<P>ctx_search({queries:[<JSON intent>[,<JSON asked>]], source:<JSON handle>}) (<bytes> B); queries:[""] is in order.`
  e.g. `mcp__plugin_context-mode_context-mode__ctx_search({queries:["cat data/part2.txt"], source:"s2"}) (13200 B); queries:[""] is in order.`
- search twin appended when the caller has a shell, `ev.agent === "claude-code"` and `sourceId !== null` (589): `SEARCH_TWIN_LINE(path, handle, terms, projectDir)` = ` Or run: node <shellWord(<hook dir>/search.mjs)> <handle> <shellWord(terms)> <shellWord(project.worktree)>` (U:constants.ts:70-72; `SEARCH_WRAPPER_FILE="search.mjs"` constants.ts:206; `terms` = intent, or "" when intent > `ECHO_MAX_BYTES` 256; `shellWord(s) = "'" + s.split("'").join("'\\''") + "'"`, constants.ts:80-82).
- persisted pointer appended only when `persistedFile !== undefined && canRead` (main session: `canRead = true`): `PERSISTED_FILE_LINE(file)` = ` The whole output is also in ` + `JSON.stringify(file)` + `; Read it with offset and limit.` (U:constants.ts:77-79). Example: ` The whole output is also in "/Users/x/.claude/projects/-p/SID/tool-results/abc.txt"; Read it with offset and limit.` `pointer = handleLine + searchTwin + persistedLine`.
- Body: `shapeDigest(text, rankQuery ?? intent, 256)` if a JSON/line-log shape is found (SHAPE_RETURN_BYTES, constants.ts:45), else `selectChunksInMemory(chunks, intent, budget, label, rankQuery)`, `budget = max(0, 96 + bytes("\n" + more) - 1 - bytes(handleLine))` (727-729; REPLACE_RETURN_BYTES 96, constants.ts:43). `rankQuery = intent + " " + lastPrompt` when the session has a prompt. Output = `body + "\n" + pointer` (721-723); an empty body gives the pointer alone.
- Encode (U:adapters/claude-code.ts:188-198,212-213): for `Bash` the replacement is `{ interrupted: false, ...host, stdout: <output>, stderr: "" }` where `host` = the host's own tool_response minus the two keys `persistedOutputPath` and `persistedOutputSize` (`const { persistedOutputPath: _p, persistedOutputSize: _s, ...host } = shape ?? {}`); every other host field (interrupted, returnCodeInterpretation, ...) is kept, and `interrupted:false` is only the default overridden by `host`. Emitted as `hookSpecificOutput.updatedToolOutput` with `hookEventName:"PostToolUse"`. The `shape` is set when the response has string stdout or stderr (readResult, claude-code.ts:137).

Tests: D:tests/prd10-hooks-runtime.test.mjs:1000-1065 (persisted output indexed whole and shaped; path outside, other session, symlink and `..` all refused; `lastHookError(env)?.stage === "persisted-output"`).

## 6. Other SessionStart output on the compaction/resume path

- That is all. For claude-code, SessionStart emits at most one `additionalContext` string: either the state block (source compact, section 1.3) or the resume hint (other sources, section 1.9), each at most once per marker. There is no routing text, no hint line, no auto-memory text, no instructions on SessionStart (U:core/hooks/dispatch.ts:164-184). PreToolUse hint texts are retired (U:constants.ts:346-347, D-M7-RR-2).
- Byte counts: resume hint 120 B with P (81 B bare); empty state block `<context_mode_state session="" upto="0">\nmore: ctx_search(queries:[], scope:"session")\n</context_mode_state>` 108 B; full JSON stdout adds the `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"..."}}` envelope with JSON string escaping (newlines become `\n`).
- Not SessionStart but the same channel after a compaction: each UserPromptSubmit, when meta `compacted:<sid>` exists, may add `<context_mode_recall>\n<lines>\n</context_mode_recall>` (`additionalContext`, onceKey `recall`), within RECALL_BUDGET_BYTES 2048 including tags, rows with BM25 `-score >= 5`, lines `#<seq> <kind>[ <tool>]: <key>\n<path>\n<body>` joined by newline, each seq sent once per session (meta `recall_seen:<sid>`); rows read = newest 340 not `cost`, this session with `seq <= compacted.seq` plus same-worktree rows of other sessions (U:core/hooks/dispatch.ts:251-271; U:core/compaction/recall.ts:72-108; U:core/journal/read.ts:49-60; tags U:constants.ts:435-436). The prompt-submit order is: pending-flag delivery (not claude-code), first-turn resume (not claude-code, it has SessionStart), then recall (dispatch.ts:188-207).
- The MCP server instructions and tool descriptions (INSTRUCTIONS_CAP 2048, DESCRIPTION_CAP 1024, SURFACE_CAP 8000, U:constants.ts:96-98) are a different channel; not read for this report.

## 7. Not determined

- Real Claude Code stdout capture of a compact SessionStart with prefix P: no fixture or test quotes one (searched D:tests, D:docs, D:bench grep `context_mode_state`; hits only for unprefixed text and README line 526). The prefixed form above is derived from code.
- Whether Claude Code sends `_meta.turn` on MCP calls: server reads it (U:entries/server.ts:357); no Claude Code-specific source says it is absent; I only established that hook rows never carry a turn (decode, claude-code.ts:157-178).
- Whether Claude Code delivers PostToolUse for AskUserQuestion with the shipped matcher: the matcher omits it (D:plugins/claude-code/hooks/claude-code.json); host behavior not checkable here.
- Full text of the `chunkText`/`selectChunksInMemory`/`shapeDigest`/`askedWords` output formats (U:core/index/chunk.ts, select.ts, shape.ts, hooks/handle-query.ts): not read, only their call sites.
- Exact shape of Claude Code's AskUserQuestion `tool_response` (the code handles a map or an array; the real host shape was not verified; ADR cites "Claude Code, v1 #586" at U:core/hooks/decision.ts:26).
- `listOptionLabels` caller: grep of `src` found none; a caller outside `src` (plugins bundle `D:plugins/claude-code/hook.mjs` is a build of src) was not checked.
- Meta table schema and `metaGet/metaSet/metaTake` implementations (U:core/store/db.ts): only the call sites were read.
