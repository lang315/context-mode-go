# cmgo upstream sync PR 2a and 2b: v2 tool surface and search: design

Date: 2026-12-04. Status: decisions approved by the owner in the grilling session (Q4, Q9, Q12, Q13, Q17-Q20, Q24, Q25, Q27, Q32-Q43). This spec covers PR 2 of the upstream v2 sync, split in two stacked PRs (Q32): **2a** tool surface and routing, **2b** search, project identity and the Bash handle.

## 0. Context

PR 1 (#21, `upstream-v2-security`) ports the security fixes. This spec moves cmgo's model-visible tool surface from TS 1.0.169 to upstream v2.2.7 (`593777a`).

Inputs:
- Gap reports in `docs/superpowers/research/2026-12-04-upstream-v2/`: `gap-tools.md` (S, T ids), `gap-hooks.md` (H, D ids), `gap-core.md` (C ids).
- Upstream facts for this spec, read from code: `docs/superpowers/research/2026-12-04-upstream-v2/pr2-facts-upstream.md` (reply templates, handles, project resolution, schemas, search formats), `pr2-facts-goldengen.md` (how to run v2 handlers headless), `pr2-blast-radius.md` (every cmgo place that names an old tool or parameter). Copy them from the session scratchpad into the repo with this spec.

Refs: `U:` is upstream v2.2.7 `src/core/` (`P:` for `src/prompt/`). `G:` is cmgo.

**Parity rule for this PR.** Where this spec ports a v2 behavior, v2.2.7 is the reference, not TS `a5e6dd31` (Q5). Exceptions are listed in §7. Ranking and chunking stay cmgo's until PR 6 (Q16), so a reply body chosen by ranking or chunking is not compared with v2 (Q33).

## 1. Scope

| PR | Item | Gap ids |
|---|---|---|
| 2a | Rename and reshape the tools: `ctx_execute` (absorbs `ctx_execute_file`), `ctx_batch`, `ctx_index` (`url` only), `ctx_purge` | T12-T15, T21 (url part), T22, T26-T28, T30 |
| 2a | Server level: MCP `instructions`, short descriptions, strict schemas, 16,384 B reply cap | S1, S2, S3, S5 |
| 2a | Routing: SessionStart block about 120 B, drop the Read/Grep/Bash tips, drop the Agent prompt block, rename tools in redirect texts | H14, D2, D3 |
| 2a | `tool_stats` rows renamed to the new tool names | Q35 |
| 2b | `ctx_search` v2 surface: `scope`, `offset`, `after`, v2 reply format, ordered source read, source card; drop `limit`, `contentType`, flood guard | T4-T6, T17-T20, T31, T35 |
| 2b | Source handles `sN`, `ctx_index` reply names the handle, `ctx_purge({source})` | T10 (handles only), T22 |
| 2b | Project identity: key = realpath of the main repo dir; per-row `worktree` and `session_id` | C13 |
| 2b | Bash compaction pointer becomes a v2 handle line | H6 |

Out of PR 2, with the PR that takes it:
- `ctx_index` `path` and `content`, folder walk: PR 3 (T1, T2). Until then no text names them.
- `ctx_resume`, `source:"decision"`, state block: PR 4 (T3, T7). Until then no text names them.
- `Same as above:`, lean hits, the small-source share cap, the lost-bet mark, JSON-row replies, RRF and the v2 chunker: PR 6 (T8, T10, T16).
- `alwaysLoad`: not ported (Q27).
- `ctx_stats`, `ctx_doctor`, `ctx_upgrade` keep cmgo's own behavior (Q17). Only their descriptions get shorter.
- Not ported at all: v2's `raw HTML` second source for a URL, `askedWords` in the handle line, the MCP-free `search.mjs` twin (Q25), `D-UNIFIED-MEMORY-1` (memory hits merged into relevance pages, Q24).

## 2. PR 2a: tool surface

### 2.1 Server level

- **Tools registered:** `ctx_execute`, `ctx_batch`, `ctx_search`, `ctx_index`, `ctx_purge`, `ctx_stats`, `ctx_doctor`, `ctx_upgrade`. `ctx_execute_file`, `ctx_batch_execute` and `ctx_fetch_and_index` are gone, with no alias (Q4). Server key stays `cmgo` (Q18).
- **Instructions:** the server sends MCP `instructions` (Q34). The text is cmgo's own, because v2's says that every large tool result is cut and that large Reads are denied, and neither is true in cmgo (H1 not ported, H2 off):

  ```
  cmgo keeps large output out of the conversation. When a step counts, sums, filters or finds something in more than about 20 lines of data (logs, test or build output, big JSON or CSV, long files, web pages), use ctx_execute (file: for one file) or ctx_batch, and print only the answer. A large Bash result is indexed and cut to its head and tail; ctx_search reads the rest. Use normal tools for small output and edits.
  ```

- **Descriptions:** each tool description is v2's text from `P:tools/<tool>.md`, with these edits so that nothing describes a feature cmgo lacks:
  - `ctx_execute`: the language list is cmgo's (`executor/runtime.go`), not "shell, powershell, ...".
  - `ctx_index`: example `ctx_index({url:"https://example.com/docs"})`, "Required: url.", and only the URL sentence (2a). The path, content and folder sentences come back in PR 3.
  - `ctx_search`: in 2a it keeps today's parameters, so its description is a short one written for them, in the v2 style (`Example: ... Required: queries.` then at most three sentences). 2b replaces it with v2's text minus the `decision` and memory-file sentences (see §3.1).
  - `ctx_purge`: v2's text, plus "Requires confirm: true." and the example `ctx_purge({project:true, confirm:true})`.
  - `ctx_stats`, `ctx_doctor`, `ctx_upgrade`: cmgo writes them in the same style. No Node, no host config tables, no "per agent".
  - Every description starts with `Example: \`...\`. Required: ...` (the registry takes the first backtick span as the correct-call example).
- **Strict schemas (S3):** an unknown field, a wrong type or a missing required field is refused, with no coercion of strings to numbers or arrays. The error is one line with `isError: true`, built as `U:tools/registry.ts:130-147` (`invalidCallLine`):
  `<tool>: <up to 3 issues joined by "; ">. Correct call: <example or corrected call>`.
  An unknown key reads `Unknown field "<f>". Fix: use "queries".` (`U:contracts/errors.ts:15`; v2 says `"queries"` for every tool, and cmgo copies it). When every issue is a missing top-level field, the detail is `<field>: missing` and the correct call is the example merged with the caller's valid fields, capped at 300 chars (`CORRECTED_CALL_CAP`).
- **Reply cap (S5):** every reply of `ctx_execute`, `ctx_batch`, `ctx_search`, `ctx_index` and `ctx_purge` passes through a UTF-8-safe cut at 16,384 B (`U:sandbox/cap.ts`). `ctx_stats` and `ctx_doctor` keep their own caps.
- **Invisible parts kept (Q12):** Python read counters (`CMGO_PY_COUNTERS`), `SandboxBytes` measurement, `tool_stats` accounting.
- **Deny checks stay server-side (PR 1, H10).** The rewritten handlers keep every check today's handlers make, before anything runs:
  - `ctx_execute`: `CheckCode` on `code` for every language, and `CheckReadPath` on `file` when set.
  - `ctx_batch`: `CheckCommand` on every command, before the first one runs.
  - A denied call returns today's text (`security.BlockedMessage`, `EmbeddedBlockedMessage`, or the `CheckReadPath` error) as one line with `isError: true`, and runs nothing.
  - Each check gets a test through the new handler.
- **Instructions reach the model with deferred tools.** Checked on 2026-12-04 in this session's own system prompt: it lists the `instructions` of MCP servers whose tools are all deferred. Claude Code sends them independently of tool loading.
- **License:** 2a copies v2 description text (Elastic-2.0). It adds the ELv2 provenance note to `README.md` that Q7 approved. The note does not exist yet.

### 2.2 `ctx_execute`

Schema (`U:tools/execute.ts:33-41`): `language` (cmgo's enum), `code` (min 1), `file?`, `intent?`, `timeoutMs?` (int, 1-600000, default 600000), `background?`, `summary?`. `cwd` and `timeout` are gone. Code runs in the project dir.

- **`file`:** resolved against the project dir. It goes through `CheckReadPath` and the code goes through the deny check, as `ctx_execute_file` does today (PR 1, H10). The path is passed in env `CTX_FILE` only. `FILE_CONTENT`, `FILE_CONTENT_PATH` and `file_path` are no longer injected (T14). A refused path keeps cmgo's message from PR 1 (§7).
- **Reply** (`U:execute.ts:139-170`, facts Q1c):
  - `combined` = stdout + (stderr when exit != 0) + hold note (`BACKGROUND_HOLD_NOTE`) when a background child held the pipes.
  - Head line `exit <code> · <bytes> B` (U+00B7), bytes = UTF-8 length of `combined`.
  - No `intent` and the head + echo + combined fit 16,384 B: exit 0 with output returns the raw output only; exit 0 with no output returns `exit 0 · 0 B\n`; any other exit returns head + `\n` + combined. `summary: true` adds the echo block `` ```<language>\n<code>\n``` `` after the head.
  - Otherwise: the output is indexed as source `ctx_execute:<first line of code>` (first 80 code points), and the reply is head + `\n` + the chunks picked by v2's `select` (`U:index/select.ts:37-61`), with cmgo's BM25 for the scores. The output is indexed with a new span chunker (`store.ChunkSpans`: line-aligned pieces of at most 4,096 B whose concatenation is the output), so the preview never repeats the overlap lines of `ChunkPlainText`. `ctx_batch` uses it too; other sources keep their chunkers, then `\n` + the `more` line `ctx_search({queries:[<intent JSON>], source:<label JSON>})` when a chunk was left out. Budget: `(fits ? 16384 : 4096) - bytes(head) - 2 - bytes(more)`.
  - `isError` = exit != 0, except shell exit 1 with empty stderr.
- **Errors** (`U:contracts/errors.ts`): `Timed out after <ms> ms. Fix: pass background: true.`, `No <lang> runtime on PATH. Fix: install it or pick another language.`, `Failed to start the process: <detail>. Fix: check the command and PATH.`, `Cancelled.`.
- **Background:** reply `started in background, pid <pid>`.

### 2.3 `ctx_batch`

Schema (`U:tools/batch.ts:25-28`): `commands: string[]` (min 1, each min 1 char), `queries: string[]` (min 1, each min 1 char). No labels, concurrency, timeout, cwd or `query_scope` (Q12; the lost parallelism is accepted).

- Commands run one at a time in the project dir. One 600,000 ms deadline covers the whole batch (`U:batch.ts` `runBatch`): a command that times out, cannot start or is cancelled stops the batch, and its block is the marker plus the error line. Each command's block starts with `$ <command>\n`. The marker is indexed and is not shown in the reply.
- All output is indexed as one source `ctx_batch:<serial>`, serial = 1 + the highest serial among this project's `ctx_batch:` labels. v2's label is `ctx_batch:<turn>:<serial>`. cmgo's server has no turn counter, so the turn is dropped (§7).
- Reply (`U:batch.ts:191-285`): lines `[exit line?, cut notice?, ...query sections, footer?]` joined by `\n`, then the 16 KB cap.
  - Exit line `exit <code>`, only when the last command ran and its exit is non-zero.
  - Each query section is `## <query>` (or `## query <n>` when the query is over 256 B), then whole chunks from this batch's source ranked by cmgo's search. When the batch's own source has no hit, the fallback searches the whole project in 2a (rows carry no session yet) and the current session from 2b on, as v2 does. When nothing matches, the section says `No hits.` or `No new section.`. Each query gets `floor((16384 - fixed) / len(queries))` bytes.
  - Footer `more: ctx_search({queries:[...], source:"<label>"})`, with a lowercase `more:` and a literal `[...]`.
  - Cut notice `Indexed <indexed> of <total> B.`, with the stop cause in front when there is one.

### 2.4 `ctx_index` (url only in 2a)

Schema: `url` (required in 2a), `source?`. `requests[]`, `concurrency`, `force`, `ttl` and the 24 h cache are gone (T34).
- Fetch stays cmgo's `internal/fetch`, including PR 1's SSRF checks, its 30 s timeout and its 50 MB cap. HTML becomes Markdown as today.
- The default label is the URL.
- **Reply in 2a:** `Indexed 1 source(s), <n> chunk(s) from <label>.`, v2's line for a source with no id (`U:tools/index.ts:181-185`). 2b switches to v2's handle form `... from s<id>. Label: <label>`. Fetch errors keep cmgo's text (PR 1 §4.C6).

### 2.5 `ctx_purge`

Schema: `confirm` (must be `true`, Q13), plus exactly one of `session` (string) or `project` (boolean). `source` arrives in 2b.
- The scope errors are v2's lines (`U:contracts/constants.ts:531-532`). In 2a they read `session or project` in place of `session, source, or project`, because 2a rejects `source`. 2b restores v2's wording.
- The success lines are v2's `PURGE_SUMMARY` (`U:tools/purge.ts:60-95`).
- With `confirm` absent or false, the reply keeps cmgo's cancel text.

### 2.6 Routing and hooks

- **SessionStart** (every source): the routing block (about 6 KB) is replaced by one line of about 120 B:
  `cmgo: for large output use mcp__cmgo__ctx_execute, mcp__cmgo__ctx_batch and mcp__cmgo__ctx_search (load them with ToolSearch).`
  The compact and resume directive is unchanged until PR 4. The block's `<ctx_commands>` section goes, because the `/ctx-*` skills cover it.
- **Tips dropped (D2):** the once-per-session Read, Grep and Bash tips (`readGuidance`, `grepGuidance`, `bashGuidance`) and the large-file Read guidance are no longer emitted. Read and Grep then route nothing, so they leave the PreToolUse matcher (`Bash|WebFetch|Agent`), which saves one hook process per Read and Grep call. The env-gated Bash read guidance and the command nudge stay as they are, off by default. Their texts name the new tools.
- **Agent prompt block dropped (D3):** `routeAgent` no longer appends anything. Agent leaves the PreToolUse matcher list only if nothing else routes it.
- **Redirect texts:** the curl/wget, inline HTTP, build and WebFetch messages keep their behavior (H18 keeps the curl/wget redirect). Tool references are renamed: `ctx_fetch_and_index(url, source)` becomes `ctx_index(url, source)`, `ctx_batch_execute` becomes `ctx_batch`, and `ctx_execute_file(path, language, code)` becomes `ctx_execute(language, code, file)`.
- **Other strings:** the compaction pointer (`G:compact/compact.go:77`) and the memory directive (`G:memory/directive.go`) name only tools that exist. Today's `ctx_index()` mention in the directive stays: it becomes true in 2a.

### 2.7 Stats, skills, docs

- **`tool_stats` migration (Q35):** one store migration renames `ctx_batch_execute` to `ctx_batch`, `ctx_fetch_and_index` to `ctx_index` and `ctx_execute_file` to `ctx_execute`. Rows that collide are merged by summing every counter.
- **Old names on read:** an old `serve` still running after the migration keeps writing old names, so stats reads also map the three old names to the new ones. `store/stats.go` `rawTools` uses the new names and the alias map.
- **Skills** (`internal/install/skills/*/SKILL.md`): `ctx-search` and `ctx-purge` name the new parameters. The other skills are checked for old names.
- **Docs:** `CLAUDE.md` (tool list, the `CMGO_PY_COUNTERS` note), `README.md`, `bench/driver.py` and the `tools/audit` scripts count adoption by the new names. The audit scripts keep the old names as aliases, so history still counts.

## 3. PR 2b: search, identity, handles

### 3.1 `ctx_search`

Schema (`U:tools/search.ts:23-30`): `queries: string[]` (may be empty), `scope?: "session"|"worktree"|"project"` (default `worktree`), `source?`, `offset?` (int >= 0), `sort?: "relevance"|"timeline"` (default `relevance`), `after?` (int >= 0, epoch ms). `limit`, `contentType` and the flood guard are gone (T18, T35).

- **Argument errors:** a non-zero `offset` with `sort:"timeline"` gives `Invalid argument offset. Fix: drop offset; page a timeline with "after".` A non-zero `after` with relevance gives `Invalid argument after. Fix: drop after, or pass sort:"timeline".` A blank `source` counts as absent.
- **Scope filters:** `session` matches `sources.session_id = <current session>`, `worktree` matches `sources.worktree = <cfg worktree>`, and `project` matches every row of the project key. In every scope, rows sort by current session first, then current worktree, then cmgo's score.
- **Relevance reply** (facts Q5, base format only):
  - Per query, a head line `Query "<q>":`, then up to 5 hits (`SEARCH_REPLY_HITS`) as `<name> #<ord>: <snippet>`.
  - `ord` is the chunk's 0-based position in its source, by rowid. The snippet is cmgo's, cut to 800 B (`SNIPPET_MAX_BYTES`).
  - When more hits exist: `More: ctx_search({queries:[...], scope:"<s>"[, source:"<arg>"], offset:<n>})`. Hits stop before a line would pass the cap minus room for the `More:` lines.
- **Zero hits:** `No hits in scope "<scope>" across <n> source(s).`, or with offset > 0, `No more hits past offset <o> in scope "<scope>" across <n> source(s).`.
  - When `source` is unknown in this scope, a second line follows: `Source "<arg>" is stored in scope "<wider>": <call> searches it.`, or `Source "<given>" is not a stored source in scope "<scope>".` (with `isError: true`).
  - The unknown-source case adds `Stored sources, newest first: <5 names>[, ...]. ctx_search({queries:[], scope:"<scope>", sort:"timeline"}) lists them all.` when any are stored. The `ctx_index({content...})` variant waits for PR 3.
- **Source resolution** (`U:store/fts.ts:706-741`):
  - Order of lookup: exact label (newest row), then handle `s<base36>`, then `<given>#...` suffix. The asked scope is tried first, then every row of the project.
  - The handler then searches by the resolved label.
  - When the label wins over a handle with the same spelling, the collision note line from `U:fts.ts:744-748` is added.
- **Source card:** with `queries: []` and a resolved `source`, the reply is the card from `U:search.ts:120-133` (`Source s<id>: label <N> B, <chunks> chunk(s), <N> B of <kind>.` ...). The label is paged at 8,192 B.
- **Ordered read:** with `source` set and no query word matching that source (`queries: [""]` always qualifies), the reply is the source text in order (`U:search.ts:401-430`).
  - Head: `Source <name> in order, bytes <s>-<e> of <total>:`.
  - Paging: the page fits 16,384 B, `end` backs up to a newline within 512 B, and offsets skip UTF-8 continuation bytes.
  - When more text remains: `More: ctx_search({queries:[""], scope:"<s>", source:"<arg>", offset:<e>})`.
  - Past the end: `No more text past offset <s> in source <name> (<total> B).`.
  - The text is the source's stored raw text (§3.3). A source with no raw text joins its chunk contents in rowid order instead.
- **Timeline:** `sort:"timeline"` ignores `queries`, as v2 does (Q40), and lists rows oldest first, from the current session's events, prior sessions' events, indexed sources and Claude auto-memory files (Q24: cmgo's memory data, v2 format).
  - Line: `[<ISO ts>] <name>[ #<seq>] <first line>`. Events carry their category as name and their event id as seq. Sources have no seq. Memory files use the name `memory <path>`.
  - Page: 20 rows, extended to the end of the last timestamp group.
  - Next page: `more: ctx_search({queries:[...], scope:"<s>", sort:"timeline", after:<ts>})`, with a lowercase `more:`.
- **Names:** a label over 256 B is shown as `s<id> [<label> (<N,NNN> B): <first 32 bytes>…]` (`U:fts.ts:799-802`). Every other label is shown as itself.
- `source:"session-events"` keeps working until PR 4 replaces the directive that names it. It is not in the description.

### 3.2 Handles

- `sources.id` is never reused. The 2b migration rebuilds `sources` with `INTEGER PRIMARY KEY AUTOINCREMENT` and keeps every id. Chunks reference `source_id`, so they need no change.
- The handle is `"s" + strconv.FormatInt(id, 36)`. It is parsed back only in canonical form: 1-10 base-36 digits, value > 0, no leading zero.
- `ctx_index` replies with v2's line naming the handle.
- `ctx_purge({source, confirm:true})` resolves `source` with no suffix form and deletes every source with the resolved label (`U:tools/purge.ts:52-57`).

### 3.3 Schema migration (one entry in `migrations`)

- **Rebuild `sources`** with:
  - `AUTOINCREMENT` ids;
  - new columns `session_id TEXT NOT NULL DEFAULT ''` and `worktree TEXT NOT NULL DEFAULT ''`;
  - `UNIQUE(project, worktree, label)` in place of `UNIQUE(project, label)`.
- **Why the unique key changes.** `Store.Index` replaces the source with the same key (`G:store/index.go:72-80`). Once two worktrees share a project key (§3.4), a common label such as `ctx_execute:ls` would otherwise let one worktree's source replace the other's. With this key a re-index replaces only within its own worktree. Label lookups take the newest row across worktrees (§3.1), and purge by label deletes all of them (§3.2), as v2 does.
- **Raw text** for the ordered read goes in a new table `source_text(source_id INTEGER PRIMARY KEY, body TEXT NOT NULL)`. Only `IndexBashOutput` fills it (Q37 (c)). Deleting a source also deletes its `source_text` row.
- **Backfill:** `worktree = project`, `session_id = ''`.
- **Writers.** From now on every writer sets `session_id` and `worktree`: the `Store.Index` callers, `IndexBashOutput` and the TS import.
- **Old binaries keep running.** Migrations run when any process opens the store (`G:store/store.go:178`), so the first hook after `go install` migrates. A `serve` started before that keeps the old code: it skips migrations when `user_version` is ahead and inserts rows with `worktree = ''`. Reads therefore treat `worktree = ''` as matching the `worktree` scope, and `session_id = ''` as matching no session. Nothing depends on a one-shot fix.

### 3.4 Project identity (C13, Q36)

New resolver in `internal/config`. It reads files only and never spawns `git`, so the hook keeps its latency budget.
1. `dir` = `CMGO_PROJECT_DIR`, then `CLAUDE_PROJECT_DIR`, then cwd, made absolute (as today).
2. `start` = `EvalSymlinks(dir)`. When `dir` does not exist, walk up to the nearest existing parent first and resolve that. The walk-up is for the `.git` search only: when no git is found, `start` keeps the missing tail (realpath of the nearest existing parent joined with the rest of `dir`), so a deleted non-git project does not take its parent's key.
3. Walk up from `start` looking for `.git`:
   - A directory is the gitdir.
   - A file holds `gitdir: <path>`, resolved against its own dir.
   - Either is valid only if `<gitdir>/HEAD` exists.
   - On success: `commonDir` = `<gitdir>/commondir` resolved (else the gitdir), then `EvalSymlinks`. `worktree` = the dir holding `.git`.
4. `repoDir` = `dirname(commonDir)` when `base(commonDir) == ".git"`, else `commonDir`. With no git, `repoDir` = `worktree` = `start`.
5. `ProjectKey` = `NormalizeProject(repoDir)`. `Worktree` = `NormalizeProject(worktree)`.

**Correction to Q36:** the keys stay lowercased on darwin. Q36 assumed that realpath returns canonical case. Go's `filepath.EvalSymlinks` keeps the case it was given, so without lowercasing, `CLAUDE_PROJECT_DIR` spelled in two cases would split a project. Today's keys are lowercased too, so the migration stays simple.

`ProjectDir` (cwd for the executor, the security `Policy` boundary, `memory.ProjectSlug`, capture) does not change. Only the store key and the new `Worktree` do.

**Key migration**, in `cmgo install` only (never in a hook):
1. Write a consistent copy with `VACUUM INTO` to `cmgo.db.bak-c13-<UTC stamp>` (Q42). Print the path.
2. For each distinct old key in `sources`, `session_meta`, `session_events`, `tool_stats` and `stats_totals` whose path exists, compute the new key and the worktree. Skip a key whose dir directly holds a `HEAD` file (Q43): it is already a repo key (a submodule's git dir, a bare repo), and resolving it again would walk into the parent repo.
3. Rewrite every row from the old key to the new key. Set `sources.worktree` to the resolved worktree.
4. Settle collisions:
   - `sources` with the same new key, worktree and label (the unique key, Q41): keep the newest `indexed_at`, and delete the others with their chunks. Two worktrees keep their own sources.
   - Exception: a serial label (`ctx_batch:<n>`, numbered per project) names a different output in each old key, so a clash is not a duplicate. The moved source takes the next free serial under the new key, and nothing is deleted. The install line reports how many older duplicates were deleted.
   - `stats_totals` and `tool_stats`: sum every counter.
   - Event tables: no collision is possible.
5. Leave keys whose path no longer exists as they are, and report how many.

The migration is idempotent: every `cmgo install` runs it, and a run with nothing to remap changes nothing and takes no backup. It does not record a done flag, because an old `serve` can still write old-style keys after it runs.

`cmgo doctor` prints a WARN with the fix `run cmgo install` when any row's key is a path that exists, holds no `HEAD` file, and resolves to a different key.

`pr2-blast-radius.md` §8 says PR 2 does not touch project-key callers. That was written before C13 entered PR 2. This section supersedes it.

### 3.5 Bash compaction handle (H6, Q25)

- `IndexBashOutput` returns the source id.
- The pointer at the end of the compacted output becomes v2's handle line (`U:contracts/constants.ts:56-60`), followed by cmgo's escape hatch:

  ```
  ctx_search({queries:["<intent>"], source:"s<id>"}) (<bytes> B); queries:[""] is in order. Verbatim: re-run the command with "# cmgo:full" at the end.
  ```

- `<intent>` is the Bash `description` when it is not blank, else the first line of the command. When it is over 256 B it becomes `...`.
- `<bytes>` is the size of the full output.
- When the index write fails, the hook does not compact and returns the original output.

## 4. Goldens and tests (Q33)

- **v2 goldens:** a new generator `tools/golden-gen/gen-v2.mjs` calls v2 handlers directly, as `tests/prd9-sandbox.test.mjs:114` does. Setup:
  - Node 24.16 (`~/.nvm/versions/node/v24.16.0/bin/node`).
  - A scratch copy of the clone, with `zod@^4`, `htmlparser2` and `typescript` installed by `npm install --ignore-scripts` in a separate scratch dir (Q22).
  - `HOME`, `CLAUDE_CONFIG_DIR`, `CONTEXT_MODE_DATA_DIR` and `CLAUDE_PROJECT_DIR` all point into scratch.
  - Normalize temp paths, timestamps, pids, session ids and source ids before writing.
  - Steps are in `pr2-facts-goldengen.md`. Run it by hand only, never from `go test`.
- **Golden files:** output goes to `testdata/golden/v2-*.json`, with allowed differences in a new `testdata/golden/V2-KNOWN-DIFFS.md`, held by the Go test in the same way as the other lists. They cover only replies that depend on neither ranking nor chunking:
  - 2a: the `ctx_execute` direct path (exit 0, empty, non-zero, soft exit, summary), its error lines (timeout, no runtime, background), the strict-schema lines, and the `ctx_batch` exit line, error blocks and footer. The `ctx_purge` row count depends on the store, so its lines are unit-tested from the v2 templates; the scope-error lines join the goldens in 2b, when the wording matches v2.
  - 2b: zero-hit, unknown-source and collision lines, argument errors, the handle line, and the ordered read. The ordered read is compared only on fixtures where v2's stored text equals the input; the generator asserts this before writing the case.
  - Kept out of v2 goldens, and covered by unit tests: the source card and the `ctx_index` reply (both carry v2's chunk count), timeline lines (they show the first chunk, and event names are cmgo's), and any `ctx_index(url)` case (it needs v2's HTTP-only net shim).
- **Ranking-dependent bodies** (the execute preview, batch sections, search hits) are covered by unit tests against cmgo's engine. Their v2 goldens come with PR 6.
- **TS goldens:**
  - The `tools.json` and `search.json` cases for tools that are removed or reshaped at the MCP level are deleted, together with their KNOWN-DIFFS rows.
  - The store-level `search.json` cases (ranking, snippets, fallback) stay until PR 6, since ranking is unchanged. Only the `contentType` case q30 goes, in 2b. The `hooks-*` goldens stay TS output.
  - The golden loader's name map grows with the three renames (it already maps `mcp__plugin_context-mode_context-mode__` to `mcp__cmgo__`).
  - Each case that still differs (tips dropped, Agent block dropped, SessionStart block) gets a `HOOKS-KNOWN-DIFFS.md` row citing this spec.
  - The `strings:*` routing-block cases are replaced by a Go test on the new 120 B line.
  - `memory-directive.json` stays TS output until PR 4.
- **Required tests beyond the goldens:**
  - Strict schema on all 5 surface tools (unknown field, wrong type, missing field, corrected call).
  - The 16 KB cap with a multi-byte character across the cut.
  - `ctx_execute({file})`: a denied path, a path outside the project, and `CTX_FILE` set while `FILE_CONTENT` is unset.
  - The `tool_stats` merge.
  - 2b: scope filters, handle round trip and no reuse after delete, purge by handle, resolver cases (plain dir, symlinked dir, linked worktree, submodule `.git` file, missing cwd, non-git dir), key migration with collisions on a copy, and the ordered read reproducing a Bash output byte for byte.
- **Hook path:** both PRs change `cmgo-hook` code (2a routing, 2b the resolver and `IndexBashOutput`). Each PR body carries `python3 -I bench/hook-latency.py bin/cmgo-hook`, taken with the 1-minute load average under 5. `hookcmd` still must not import `mcpserver`, `executor` or `fetch`.
- **Standard evidence:** `gofmt -l .`, `go vet ./...`, `go test ./... -count=1`, the `-race` tail.

## 5. Rollout

- **2a and 2b are installed together (Q38).** 2a merges on its own but is not installed until 2b is merged: 2a's empty-intent pointer `ctx_search({queries:[""], source:...})` needs 2b's ordered read, and 2a's `ctx_search` still has the flood guard.
- Both PRs need `go install ./cmd/...` and `cmgo install`, on owner request only. `install` refreshes the embedded skills, and in 2b it also runs the key migration, which takes its own backup.
- **Back up first.** Copy `cmgo.db` (after a WAL checkpoint) **before** `go install`. Both PRs add store migrations, and the first hook after `go install` runs them. The C13 backup in `cmgo install` comes too late to cover them.
- **Mixed window:** once the new hook is installed, it names the new tools. A running `serve` still exposes the old ones until `/mcp` reconnects or a new session starts. Reconnect after installing.
- **Success check** (Q23, Q27): one week after the 2a+2b install, rerun the net accounting scripts and compare `ctx_*` adoption with the week before. If adoption drops, grow the instructions text before PR 3.

## 6. Order of work

- 2a: server level and strict schema → `ctx_execute` → `ctx_batch` → `ctx_index` → `ctx_purge` → routing and hooks → stats migration, skills and docs → v2 goldens.
- 2b: schema migration and handles → resolver and `Worktree` → `ctx_search` → purge by source and the `ctx_index` handle → H6 → key migration in install, plus the doctor WARN → v2 goldens.

## 7. Deliberate differences from v2 (list in V2-KNOWN-DIFFS where a golden case shows them)

| Where | cmgo | v2 | Why |
|---|---|---|---|
| `ctx_purge` | requires `confirm: true` | no confirm | Q13: irreversible |
| `ctx_execute({file})` refused path | PR 1 boundary/deny message | `OUTSIDE_ROOT` line | PR 1 message suggests the exact `Read(//...)` rule |
| `ctx_execute` languages | cmgo's 12-value enum; another value is a schema error | 5 named + any string, then a PATH lookup | executor unchanged; "No bash runtime on PATH" would be false advice |
| `ctx_batch` label | `ctx_batch:<serial>` | `ctx_batch:<turn>:<serial>` | no turn counter in `serve` |
| `ctx_index` fetch | cmgo fetcher (30 s, 50 MB, private ranges only in strict) | 600 s, private blocked always | Q28 |
| `ctx_index` URL | no `(raw)` second source | raw HTML kept | disk; nothing reads it |
| MCP instructions | cmgo text (§2.1) | v2 text | H1/H2 not ported |
| `ctx_stats`/`ctx_doctor`/`ctx_upgrade` | cmgo's own | v2's | Q17 |
| search memory | Claude auto-memory, timeline only | project instruction files, merged into hits | Q24 |
| handle line | no `asked` words, no `search.mjs` twin, adds `# cmgo:full` hint | both present | Q25 |
| search ranking, snippets, chunking | cmgo's | v2's | until PR 6 |

## 8. Owner decisions taken after review

- **Raw text for the ordered read (Q37 (c), approved 2026-12-04).** cmgo's plain-text chunker trims sections and overlaps lines, so its chunks are not spans of the input, and joining them cannot give the exact in-order read v2 promises.
  - Raw text is stored only for Bash compaction sources: at most 30,000 B each, and they are what the H6 handle points at.
  - Every other source falls back to its chunks joined in rowid order, which is not exact.
  - Storing raw text for every source was rejected: it costs one more copy of the text and cuts against the low-disk-writes goal. 2a's span chunker (`store.ChunkSpans`, §2.2) already makes `ctx_execute` and `ctx_batch` sources exact spans, so the fallback (chunk contents joined with no separator, in rowid order) is exact for them too. URL and imported sources stay approximate until PR 6 brings the v2 chunker.
- **Keys stay lowercased (Q36 correction, approved 2026-12-04).** Tested on this machine: `filepath.EvalSymlinks` returns `.../PROJ` for a dir created as `Proj`. It keeps the input case and does not give the canonical one. Unlowercased keys would split one project when `CLAUDE_PROJECT_DIR` is spelled in two cases.
- **Install 2a with 2b (Q38, approved 2026-12-05).** See §5. The success check is measured after both are installed.
- **Read and Grep leave the PreToolUse matcher (Q39, approved 2026-12-05).** With the tips dropped (D2) the hook does nothing for them. This saves one `cmgo-hook` process per Read or Grep call. Accepted cost: the statusline loses the `read-redirected` events, the "bytes avoided" of Reads over 50 KB.
- **Agent PreToolUse matcher:** removed only when no other routing needs it. It is decided in the plan after a grep, and it needs no owner input.
- **Timeline ignores queries (Q40, approved 2026-12-05).** As in v2's `ftsQueryTimeline`. The resume directive searches `source:"session-events"` in relevance order, which still filters by query.
- **Remap collisions per worktree (Q41, approved 2026-12-05).** Settled on the unique key `(project, worktree, label)`, so linked worktrees keep their own sources.
- **Backup with `VACUUM INTO` (Q42, approved 2026-12-05).** A consistent copy while the DB is open, with no separate checkpoint-and-copy step.
- **Repo keys are never remapped (Q43, approved 2026-12-05).** A submodule's key is its git dir and a bare repo's key is its `.git`-less dir. Both hold `HEAD`, and resolving them again gives the parent repo's key, so remap and doctor skip such keys. A test pins that `Resolve` is stable on every other key.
