# PR2 blast radius: old MCP tool names and params

Read-only search of `/Users/lang/GolandProjects/github.com/lang315/context-mode-go` (branch `upstream-v2-security`). Nothing was edited, no cmgo/go install/npm/node run. Quotes are cut to about 100 characters.

Scope note: tool handlers (`internal/mcpserver/*.go` registrations and schemas) are listed in area 0 for completeness. They are the files being rewritten, so the other areas are what must change with them.

## 0. Tool handlers (for reference, being rewritten)

| file:line | what | quote |
|---|---|---|
| internal/mcpserver/batch.go:104 | registers `ctx_batch_execute` | `Name: "ctx_batch_execute",` |
| batch.go:46 | example text | `EXAMPLE: ctx_batch_execute(` |
| batch.go:79-98 | schema: `timeout`, `concurrency`, `cwd`, `query_scope` | `"query_scope": {` |
| batch.go:116-164 | parse of `label`, `timeout`, `concurrency`, `cwd`, `query_scope` | `if sc, ok, err := a.String("query_scope")` |
| batch.go:376-378 | output scope note and tip | `Queries searched the entire persistent index (query_scope: \"global\")` |
| batch.go:357 | output-cap hint | `use ctx_search(queries: [\"%s\"]) for details` |
| internal/mcpserver/args.go:146 | type comment | `// Command is one ctx_batch_execute entry.` |
| args.go:165 | `label` read from command object | `label, l := x["label"].(string)` |
| internal/mcpserver/executefile.go:17 | registers `ctx_execute_file` | `Name: "ctx_execute_file",` |
| executefile.go:78 | description | `Read a file into a sandboxed FILE_CONTENT variable and run code over it.` |
| executefile.go:96-97 | examples using FILE_CONTENT | `EXAMPLE: ctx_execute_file(path: "huge.log", language: "javascript", code: ...` |
| executefile.go:113 | schema text | `Code to process FILE_CONTENT (file_content in Elixir).` |
| executefile.go:115 | schema `timeout` | `"timeout": {` |
| executefile.go:54 | raw size from `path` via `ProjectDir` | `raw = fileSize(d.Cfg.ProjectDir, path) + ...` |
| internal/mcpserver/fetchindex.go:75 | registers `ctx_fetch_and_index` | `Name: "ctx_fetch_and_index",` |
| fetchindex.go:28 | example | `EXAMPLE: ctx_fetch_and_index(` |
| fetchindex.go:39-54 | schema: `requests`, `concurrency`, `force`, `ttl` | `"force": {"type": ["boolean", "string"], ...` |
| fetchindex.go:98-106, 155 | parse of `concurrency`, `ttl`, `force`, `requests` | `arr, hasRequests, err := a.Array("requests")` |
| fetchindex.go:111 | error text | `ctx_fetch_and_index requires either \`url\` (single) or \`requests: [...]\`` |
| internal/mcpserver/fetchindex_format.go:14 | truncation hint | `use ctx_search() for full content` |
| fetchindex_format.go:95 | cache text | `To refresh: call ctx_fetch_and_index again with \`force: true\`.` |
| internal/mcpserver/execute.go:44 | parse of `timeout` (becomes `timeoutMs`) | `ms, ok, err := a.Number("timeout")` |
| execute.go:130 | parse of `cwd` (dropped) | `cwd, _, err := a.String("cwd")` |
| execute.go:207 | schema `timeout` | `"timeout": {` |
| execute.go:216 | schema `cwd` (dropped) | `"cwd": {` |
| execute.go:167-193 | examples and description | `ctx_execute(language: "javascript", code: ...` |
| internal/mcpserver/search.go:55 | schema `limit` (dropped) | `"limit": {"type": ["number", "string"], "default": 3, ...` |
| search.go:57 | schema `contentType` (dropped) | `"contentType": {"type": "string", "enum": ["code", "prose"], ...` |
| search.go:35 | description of `contentType` | `pass \`contentType: \"code\"\` to surface implementation snippets` |
| search.go:46 | example | `EXAMPLE: ctx_search(queries: [...], source: "react-docs", contentType: "code", limit: 5)` |
| search.go:75 | flood guard instance | `guard := &floodGuard{} // one server per process` |
| search.go:93, 116-122 | parse of `contentType` | `return sa, errors.New(\`contentType: expected "code" or "prose"\`)` |
| search.go:108 | parse of `limit` | `if n, ok, err := a.Number("limit"); err != nil {` |
| search.go:138 | handler takes guard | `func searchTool(d *Deps, guard *floodGuard, raw json.RawMessage)` |
| search.go:162, 206, 211 | hint text naming old tools | `Use ctx_batch_execute(commands, queries) for your next research step.` |
| search.go:28, 67-72 | description naming old tools | `ctx_batch_execute(commands, queries) — run commands, auto-index output` |
| search.go:170 | `ContentType` and `Limit` into store opts | `opts := store.SearchOpts{Project: project, Source: sa.source, ContentType: sa.contentType, ...` |
| internal/mcpserver/floodguard.go:8, 15-31 | flood guard (dropped) | `// ctx_search throttle defaults (S:2457-2459)` |
| internal/mcpserver/purge.go:25-26 | description, old params | `Per-session: ctx_purge(confirm: true, sessionId: "<uuid>")` |
| purge.go:30-31 | ambiguity rules | `sessionId and scope:'project' together return 'ambiguous - pick one'.` |
| purge.go:37-38 | examples | `EXAMPLE: ctx_purge(confirm: true, scope: "project")` |
| purge.go:47-48 | schema `sessionId`, `scope` | `"sessionId": {"type": "string", ...` / `"scope": {"type": "string", "enum": ["session", "project"]` |
| purge.go:78, 82 | parse of `sessionId`, `scope` | `sessionID, _, err := a.String("sessionId")` |
| purge.go:90-91, 102 | error text | `Ambiguous purge: sessionId implies scope:'session', cannot combine with scope:'project'.` |
| purge.go:104, 114, 119 | project key use | `rows, err := d.Store.PurgeSession(sessionID, d.Cfg.ProjectKey)` |
| internal/mcpserver/ctxstats.go:23 | registers `ctx_stats` (name unchanged) | `Name: "ctx_stats",` |
| internal/mcpserver/doctor.go:20, upgrade.go:22 | `ctx_doctor`, `ctx_upgrade` (names unchanged) | `Name: "ctx_doctor",` |
| internal/mcpserver/execute.go:109 | registers `ctx_execute` | `Name: "ctx_execute",` |
| internal/mcpserver/intent.go:51-65 | hint text | `Use ctx_search(queries: [...]) to explore the indexed content.` |
| internal/mcpserver/server.go:24 | comment | `cmgo's path for ctx_doctor and ctx_upgrade` |

## 1. internal/routing (routing block text, redirect and deny messages, tips)

| file:line | what | quote |
|---|---|---|
| internal/routing/text.go:7 | `ToolPrefix` = `mcp__cmgo__` (all `$T` expand to this) | `const ToolPrefix = "mcp__cmgo__"` |
| text.go:28 | ToolSearch bootstrap lists old names | `ToolSearch(query: "select:$Tctx_batch_execute,$Tctx_search,$Tctx_execute,$Tctx_execute_file,$Tctx_fetch_and_index")` |
| text.go:36 | GATHER step (routing block) | `1. GATHER: $Tctx_batch_execute(commands, queries)` |
| text.go:41 | PROCESSING step | `3. PROCESSING: $Tctx_execute(language, code) \| $Tctx_execute_file(path, language, code)` |
| text.go:46 | Bash tip | `→ use $Tctx_batch_execute or $Tctx_execute.` |
| text.go:47 | Read tip, file analysis | `→ use $Tctx_execute_file. Read stays correct when you intend to Edit the file` |
| text.go:48 | WebFetch tip | `WebFetch → use $Tctx_fetch_and_index; full network access` |
| text.go:49 | file-write rule | `$Tctx_execute and $Tctx_execute_file for file writes` |
| text.go:53 | file-write rule | `$Tctx_execute, $Tctx_execute_file, and Bash subprocesses do not persist edits` |
| text.go:70 | comment | `and ctx doctor shows the report ctx_doctor returns (strings:ctx-doctor).` |
| text.go:72-86 | `<ctx_commands>` block (names `stats`, `doctor`, `upgrade`, `purge` MCP tools) | `→ Call doctor MCP tool and show its report as it is` |
| text.go:83 | purge command text (no tool name, says "purge MCP tool with confirm: true") | `Only after the user confirms, call purge MCP tool with confirm: true` |
| text.go:112 | Bash guidance tip | `When you intend to PROCESS the output (filter, count, parse, aggregate), use $Tctx_batch_execute(commands, queries` |
| text.go:113 | curl/wget deny message | `context-mode: curl/wget redirected. Call $Tctx_execute(language, code) to fetch the URL` |
| text.go:114 | inline HTTP deny message | `context-mode: Inline HTTP redirected. Call $Tctx_execute(language, code) to fetch` |
| text.go:115 | build tool deny head | `context-mode: Build tool redirected. Call $Tctx_execute(language: \"shell\", code: \"` |
| text.go:117 | WebFetch deny head | `context-mode: WebFetch redirected. Call $Tctx_fetch_and_index(url: "` |
| text.go:118 | WebFetch deny tail | `", source: "...") to fetch + index the page, then $Tctx_search(queries: [...])` |
| text.go:138 | Bash long-output tip (`$Tctx_execute_file` family) | `This command prints about %d KB (%s) straight into your conversation.` |
| text.go:139 | Bash short-output tip | `to analyze it use $Tctx_execute_file or $Tctx_batch_execute; or p` |
| internal/routing/format.go:15 | fallback reason (redirect text) | `Redirected to ctx_execute / ctx_fetch_and_index. Call ctx_execute(language, code) to fetch` |
| internal/routing/route.go:51, 99 | comments only | `no ctx_* or external-MCP branches` / `point at ctx_* tools pass through` |
| internal/routing/route.go:101 | `MCPReady` gate for redirects | `return !subagent && d.MCPReady != nil && d.MCPReady()` |
| internal/routing/route.go:173 | `file_path` read from Read input (Read tool, not cmgo param) | `path, _ := in.String("file_path")` |
| internal/routing/readguard.go:42-46 | MCPReady gate for Bash read guidance | `if min == 0 \|\| d.MCPReady == nil {` |
| internal/routing/mcpready.go:14-23 | MCP-ready sentinel (no tool names) | `const sentinelPrefix = "mcp-ready-"` |

Total in internal/routing non-test: 15 lines in text.go plus 1 in format.go, and the comments.

## 2. internal/compact and internal/hookcmd (pointer text, MCPReady, matchers)

| file:line | what | quote |
|---|---|---|
| internal/compact/compact.go:77 | compaction pointer text names `ctx_search` with `source` | `[cmgo: the full output is indexed as %q. Search it: ctx_search(queries: [\"...\"], source: %q).` |
| compact.go:77 (cont.) | re-run hint | `Need it verbatim? Re-run the command with %q at the` (no old tool name) |
| internal/hookcmd/hookcmd.go:218 | MCPReady wired into routing | `MCPReady:   func() bool { return routing.MCPReady(h.runDir) },` |
| hookcmd.go:264 | compaction skipped when MCP not ready | `\|\| !routing.MCPReady(h.runDir) {` |
| hookcmd.go:200, 233, 288 | `tool_name` read for dispatch (no hard-coded cmgo names) | `tool, _ := h.in.String("tool_name")` |
| hookcmd.go:213, 216 | `ProjectDir` and `Policy` into routing and security | `Policy:     security.NewPolicyDir(h.cfg.ProjectDir, h.cfg.ClaudeDir),` |
| hookcmd.go:278 | Bash output stored under project key | `st.IndexBashOutput(h.cfg.ProjectKey, label, h.sid, ...)` |
| internal/install/hooks.go:10 | PostToolUse/PreToolUse matchers: built-in tool names only, no `mcp__cmgo__` entry | `const postMatcher = "Bash\|Read\|Write\|Edit\|NotebookEdit\|Glob\|Grep\|TodoWrite\|...` |

No hook matcher names an old `ctx_*` tool. Renaming MCP tools does not change `hooks.go`.

## 3. internal/install (matchers, skills, permissions) and skill files

| file:line | what | quote |
|---|---|---|
| internal/install/hooks.go:14-17 | hook event table (`Matcher` column) | `{"PostToolUse", "posttooluse", postMatcher},` |
| internal/install/mcp.go:53 | MCP registration `cmgo serve` (name `cmgo`, unchanged) | `return claude(o, "mcp", "add", "--scope", "user", "cmgo", "--", o.Binary, "serve")` |
| internal/install/skills.go:18-19 | embeds `skills/` dir | `//go:embed skills` |
| internal/install/install.go:59 | `installSkills` (writes the 5 skill files) | `if err := installSkills(o); err != nil {` |
| internal/install/skills_test.go | test of embedded skills (1 match for skill names) | (count only) |
| internal/install/skills/ctx-search/SKILL.md:4 | description | `Search cmgo's knowledge base and session memory with ctx_search.` |
| ctx-search/SKILL.md:11 | tool call name | `1. Call the \`mcp__cmgo__ctx_search\` MCP tool. Put every related question in one \`queries\` array` |
| ctx-search/SKILL.md:13 | `source` param (stays) | `3. Pass \`source\` when the user names an indexed label ... from \`ctx_fetch_and_index\`.` |
| ctx-search/SKILL.md:15 | names `ctx_batch_execute` and `ctx_fetch_and_index` | `To add content, use \`ctx_fetch_and_index\` for URLs or \`ctx_batch_execute\` for command output.` |
| ctx-search/SKILL.md:18 | `limit` param (dropped) | `{ "queries": ["token refresh", "auth middleware"], "limit": 5 }` |
| internal/install/skills/ctx-purge/SKILL.md:14 | `sessionId` (renamed to `session`) | `**Session** (\`sessionId\`): deletes that session's events only.` |
| ctx-purge/SKILL.md:21 | tool name | `call the \`mcp__cmgo__ctx_purge\` MCP tool:` |
| ctx-purge/SKILL.md:22 | session param (renamed) | `session: \`{ "confirm": true, "sessionId": "<id>" }\`` |
| ctx-purge/SKILL.md:23 | project param (`scope` becomes `project:true`) | `project: \`{ "confirm": true, "scope": "project" }\`` |
| ctx-purge/SKILL.md:26 | tool name | `\`ctx_purge\` is the only way to delete cmgo data.` |
| internal/install/skills/ctx-doctor/SKILL.md:11 | tool name (unchanged) | `Call the \`mcp__cmgo__ctx_doctor\` MCP tool (no parameters).` |
| internal/install/skills/ctx-stats/SKILL.md:12 | tool name (unchanged) | `Call the \`mcp__cmgo__ctx_stats\` MCP tool (no parameters).` |
| internal/install/skills/ctx-upgrade/SKILL.md:12 | tool name (unchanged) | `Call the \`mcp__cmgo__ctx_upgrade\` MCP tool (no parameters).` |

Permissions: `internal/install` writes no `permissions` or `allow` entries (grep found none). No allow rule for `cmgo__ctx` is written by install.

Skill markdown lives at `internal/install/skills/<name>/SKILL.md` (5 skills: ctx-doctor, ctx-purge, ctx-search, ctx-stats, ctx-upgrade), embedded by `internal/install/skills.go:18-19`. Each file carries a hash marker, so edited copies are left alone on upgrade (`skills.go:21-24`).

Live settings: `~/.claude/settings.json` has 0 lines matching `cmgo__ctx`. `~/.claude/settings.local.json` does not exist.

## 4. internal/stats, internal/store tool_stats, internal/doctor

| file:line | what | quote |
|---|---|---|
| internal/store/stats.go:156 | `rawTools` map keyed by old tool names; drives raw-bytes sum | `var rawTools = map[string]bool{"ctx_execute": true, "ctx_execute_file": true, "ctx_batch_execute": true, "ctx_fetch_and_index": true, BashCompactTool: true}` |
| store/stats.go:155 | comment | `others (ctx_search, ctx_purge, ctx_stats) only return bytes.` |
| store/stats.go:266 | comment on cache hits | `ctx_fetch_and_index cache hit keeps out (stats spec §1.3).` |
| store/stats.go:13 | field comment | `ctx_execute calls whose kept bytes could not be counted` |
| store/stats.go:124, 131, 174 | comments | `StatsQuery identifies the cmgo serve process asking for ctx_stats.` |
| internal/store/store.go:118 | comment | `ctx_execute calls whose kept bytes cannot be measured` |
| internal/store/readonly.go:61-64 | reads `tool_stats` rows (name is data, no literal) | `var tools []ToolStat` |
| internal/stats/report.go:33 | comment listing raw tools | `ctx_execute, ctx_execute_file, ctx_batch_execute, ctx_fetch_and_index,` |
| stats/report.go:99 | output text | `"  ·  %d ctx_execute %s not measured"` |
| stats/report.go:75 | per-tool row printed with `t.Tool` (names come from DB) | `fmt.Fprintf(&b, "  %-22s %4d calls ...", t.Tool, ...)` |
| stats/units.go:1 | comment | `Package stats renders the ctx_stats report` |
| internal/doctor/env.go:2 | comment | `ctx_doctor and renders them as the TS [OK]/[WARN]/[FAIL]` |
| internal/doctor/checks.go:70 | comment | `checkRuntimes lists the languages ctx_execute can run here.` |
| doctor/settings.go | no tool names (version and hook checks only) | (none) |

Risk for stats: `tool_stats` stores the tool name as data. Old rows keep names like `ctx_batch_execute`. Once the handler records `ctx_batch`, lifetime `rawTools` sums and the per-tool table will split. Either keep a mapping for old names in `rawTools`, or accept the split and say so.

## 5. internal/memory and internal/capture

| file:line | what | quote |
|---|---|---|
| internal/memory/directive.go:10-11 | search tool name for the resume directive | `const searchTool = "mcp__cmgo__ctx_search"` |
| memory/directive.go:92 | directive text names `ctx_index()`, which does not exist yet (TS text) | `b.WriteString("\nDo NOT call ctx_index() — data is already indexed.")` |
| memory/automemory.go:16 | comment | `MemoryHit is one auto-memory match for ctx_search timeline mode.` |
| memory/group.go:27 | comment, no tool name | (none) |
| internal/capture/tools.go:50-68 | capture switch: `Read`, `Edit`, `NotebookEdit`, `Write`, `Glob`, `Grep` (built-in tools only, no `mcp__` or `ctx_` case) | `case "Write":` |
| capture/tools.go:51, 61, 65 | `file_path` read from built-in tool input (not cmgo params) | `path := inputString(c.input, "file_path", "")` |
| capture/plan.go:33 | `file_path` read from Write/Edit input (not cmgo) | `path := inputString(c.input, "file_path", "")` |
| capture/session.go:13 | comment | `PostToolUseFailure records a failed tool call` |

Capture does not key on `mcp__cmgo__ctx_*` names. `ctx_*` calls are only recorded through `tool_stats` (area 4). No code change needed in capture for the rename.

## 6. testdata/golden and KNOWN-DIFFS

Counts are by parsing each JSON (case IDs given where the file has them).

| file | occurrences | case IDs / notes |
|---|---|---|
| testdata/golden/tools.json | 19 steps, all `tool: ctx_*`; `ctx_batch_execute` in 6 steps, `ctx_search` in 13 | steps t01-t19. `ctx_batch_execute`: t02, t03, t04, t05, t06, t17 (per `tools/golden-gen/gen.mjs`). `ctx_search` with `contentType`/`limit`: t09 (`{ queries: ["Pool"], contentType: "code", limit: 5 }`). Note: `tools.json` `steps[].text` also includes `ctx_search is a follow-up tool` (t01 `text`) |
| testdata/golden/search.json | 36 cases; every case has `limit` and `contentType` keys (harness shape); non-empty `contentType` only in q30 | ids q01-q36. q30 uses `contentType: "code"`. `limit` values 1, 3, 5 |
| testdata/golden/hooks-pretooluse.json | 23 cases with `mcp__cmgo__ctx_*` tool: `ctx_batch_execute`, `ctx_execute`, `ctx_execute_file` | case index `i`: 0, 3, 4, 5, 6, 7, 8, 16, 17, 18, 19, 20, 21, 22, 23, 25, 26, 27, 28, 29, 30, 31, 36. The `ctx_batch_execute` and `ctx_execute_file` ones (28-31) are the deny/rewrite rows |
| testdata/golden/hooks-capture.json | 1 (case `mcp tool (dead on CC: matcher exact)`) | 25 cases in `toolCases` mention `file_path` or `Read`/`Edit`/`Write` (built-in tools, unchanged) |
| testdata/golden/hooks-strings.json | 3 routing blocks mention `ctx_` or `$T` | `routing_block_claude`, `agent-routing-suffix`, `routing_block_session`. These carry the routing text in area 1 |
| testdata/golden/memory-directive.json | 20 cases (directive text uses `mcp__cmgo__ctx_search`) | full/compact, full/resume, only-session-start/compact, leg/resume, leg-tie/compact, trunc/compact, trunc-exact/resume, trunc-astral/compact, plan-rejected/resume, plan-active-filewrite/resume, plan-active/resume, plan-completed/resume, plan-approved-after-rejected/resume, tasks/compact, tasks-all-done/resume, files-rules-env/resume, prompts/compact, prompts/resume, mcp-data-only/resume, rules-headings/resume |
| testdata/golden/memory-autoinjection.json | 2 | case `full` |

KNOWN-DIFFS mentions (old names in IDs or text):

| file:line | id | note |
|---|---|---|
| testdata/golden/HOOKS-KNOWN-DIFFS.md:23 | `pretooluse:25` | `ctx_execute` is not a PreToolUse matcher |
| HOOKS-KNOWN-DIFFS.md:24 | `pretooluse:26` | `ctx_execute` is not a PreToolUse matcher |
| HOOKS-KNOWN-DIFFS.md:25 | `pretooluse:28` | `ctx_execute_file` is not a PreToolUse matcher |
| HOOKS-KNOWN-DIFFS.md:26 | `pretooluse:29` | `ctx_batch_execute` is not a PreToolUse matcher |
| HOOKS-KNOWN-DIFFS.md:27 | `pretooluse:30` | `ctx_batch_execute` is not a PreToolUse matcher |
| HOOKS-KNOWN-DIFFS.md:30 | `strings:ctx-purge` | purge text, mentions `ctx purge` action |
| HOOKS-KNOWN-DIFFS.md:31 | `strings:ctx-doctor` | mentions `ctx_doctor` |
| HOOKS-KNOWN-DIFFS.md:32-34 | `routing:bash-read-guidance`, `posttooluse:bash-compact`, `sessionstart:context-cap` | no old names, listed for completeness |
| testdata/golden/KNOWN-DIFFS.md:48-70 | `executor:python-counters`, `stats:kept-not-measured`, `stats:lifetime-split`, `stats:bash-compact` (line 69-70) | `ctx_execute`/`ctx_stats` counters. Keep names, or update the IDs when `ctx_execute` changes |
| testdata/golden/MEMORY-KNOWN-DIFFS.md:5 | (directive) | `name is mcp__cmgo__ctx_search` |

Important for PR2: `HOOKS-KNOWN-DIFFS.md` rows 25-29 and the `pretooluse` golden expectations pin the old names. A rename changes what is in the golden file for these rows, so the golden files and KNOWN-DIFFS must move in the same change.

## 7. tools/, bench/, CLAUDE.md, docs/, README

| file:line | what | quote |
|---|---|---|
| tools/golden-gen/gen.mjs:43 | comment on option keys | `opts: limit, source, contentType, mode` |
| gen.mjs:74, 113, 129-132 | FTS helper with `contentType` | `const rs = store.searchWithFallback(query, limit, o.source, o.contentType, o.mode ?? "like");` |
| gen.mjs:163-217 | golden case generator uses `ctx_batch_execute` (t02-t06, t17) and `ctx_search` with `contentType`/`limit` (t09) and `query_scope` (line 193) | `["t09", "ctx_search", { queries: ["Pool"], contentType: "code", limit: 5 }],` |
| gen.mjs:277 | required tool list | `for (const need of ["ctx_batch_execute", "ctx_search"]) {` |
| tools/golden-gen/gen-hooks.mjs:77-82 | pretooluse cases use `ctx_execute`, `ctx_execute_file`, `ctx_batch_execute` | `[x("ctx_execute_file"), { path: "a/.env", language: "shell", code: "cat" }, true],` |
| gen-hooks.mjs:81-82 | batch cases | `[x("ctx_batch_execute"), { commands: [{ label: "L", command: "sudo id" }] }, true],` |
| gen-hooks.mjs:140 | sample MCP tool name | `mcp__plugin_context-mode_context-mode__ctx_search` |
| tools/golden-gen/gen-memory.mjs:27 | comment | `The search tool name is mcp__cmgo__ctx_search` |
| gen-memory.mjs:67-68, 186-188 | memory input rows naming `ctx_search`, `ctx_execute` | `["mcp", "mcp", "ctx_search: auth", 11],` |
| tools/audit/subagent_probe.py:44, 69 | prefix match `mcp__cmgo__ctx_` | `r["listed_cmgo"] \|= "mcp__cmgo__ctx_" in s` |
| tools/audit/compact_audit.py:5, 67, 79-95 | expects `ctx_search` with `source` after a compacted Bash | `if (n2.endswith("ctx_search") and i2.get("source") == label) or rerun:` |
| tools/audit/cmgo_audit.py:147, 294-304, 350, 506, 600 | `ctx_execute` counts and language mix | `if fam(n) and n.endswith("ctx_execute"):` |
| tools/audit/METHOD.md:34 | `ctx_execute` language mix | `the language mix of \`ctx_execute\` calls comes from tool_use inputs` |
| bench/driver.py:101-106 | smoke driver calls old tools | `s.call("ctx_execute_file", {"path": "notes.txt", "language": "shell", "code": 'echo "$FILE_CONTENT" \| wc -l'})` |
| bench/driver.py:104 | batch call | `s.call("ctx_batch_execute", {"commands": [{"label": "ls", "command": "ls"}], "queries": ["notes"]})` |
| bench/driver.py:105 | fetch call | `s.call("ctx_fetch_and_index", {"url": url, "source": "bench"})` |
| bench/hook-latency.py:66, 166-200 | hook payloads use `Read`/`Bash` (built-in), no old MCP names | `{"tool_name": "Read", "tool_input": {"file_path": ...` |
| bench/no-node.py:3 | comment | `(JavaScript/TypeScript inside ctx_execute excepted).` |
| CLAUDE.md:47 | architecture list of MCP tools (old names) | `` `ctx_execute`, `ctx_execute_file`, `ctx_batch_execute`, `ctx_search`, `ctx_fetch_and_index` `` |
| CLAUDE.md:50 | config list (`CMGO_*` env, no tool names) | `CMGO_PY_COUNTERS` (`ctx_execute`) |
| README.md:94-97 | tool table with old names | `\| \`ctx_execute_file\` \| Same, with a file's content passed to the code \|` |
| README.md:96 | batch row | `\| \`ctx_batch_execute\` \| Run several commands, index their output, answer search queries in one call \|` |
| README.md:97 | fetch row | `\| \`ctx_fetch_and_index\` \| Fetch URLs (SSRF-guarded), convert HTML to Markdown, index it \|` |
| README.md:80-84 | slash-command table naming `ctx_search`, `ctx_doctor`, `ctx_upgrade`, `ctx_purge` | `\| \`/ctx-purge\` \| Asks for the scope, warns, then calls \`ctx_purge\` \|` |
| README.md:118 | stats note | `ctx_stats reports measured bytes` |

docs/ (file names only, per request; contents not read):
- docs/superpowers/specs/: 2026-10-20-cmgo-core-design.md, 2026-10-21-cmgo-hooks-design.md, 2026-10-21-cmgo-session-memory-design.md, 2026-10-21-cmgo-stats-design.md, 2026-10-21-cmgo-bash-read-guidance-design.md, 2026-10-22-cmgo-python-sandbox-bytes-design.md, 2026-10-22-cmgo-subagent-routing-design.md, 2026-10-22-cmgo-kept-not-measured-design.md, 2026-12-04-cmgo-upstream-security-design.md
- docs/superpowers/plans/: 2026-10-21-cmgo-core.md, 2026-10-21-cmgo-stats.md, 2026-10-21-cmgo-session-memory.md, 2026-10-21-cmgo-hooks.md, 2026-10-21-cmgo-doctor-import.md, 2026-10-21-cmgo-bash-read-guidance.md, 2026-10-22-cmgo-python-sandbox-bytes.md, 2026-10-27-cmgo-bash-compact.md
- docs/superpowers/research/2026-12-04-upstream-v2/: gap-tools.md, gap-core.md, gap-hooks.md, repro-c2-c8.md (the gap-tools.md file is the upstream v2 tools gap; it is the most relevant doc)

Docs are historical records (spec/plan). They name old tools throughout. Leave them as they are, unless the owner wants a record of the rename.

## 8. internal/config and project key callers

Definitions:

| file:line | what | quote |
|---|---|---|
| internal/config/config.go:15 | `ProjectDir` field | `ProjectDir  string // absolute project dir, as given (used as cwd)` |
| config.go:16 | `ProjectKey` field, stored in `sources.project` | `ProjectKey  string // NormalizeProject(ProjectDir), stored in sources.project` |
| config.go:44 | env `CMGO_PROJECT_DIR` | `project := getenv("CMGO_PROJECT_DIR")` |
| config.go:62-63 | both set from the normalized abs path | `ProjectKey:  NormalizeProject(abs),` |
| config.go:81-83 | `NormalizeProject`, lowercases on darwin | `func NormalizeProject(abs string) string {` |

The store has no separate project hash. The project key is the normalized path string (`sources.project`, `session_meta`, `tool_stats`, `session_events`). `memory.ProjectSlug` is a separate thing: Claude Code's directory name.

Callers of `ProjectKey` (store keys, search and purge):

| file:line | use |
|---|---|
| cmd/cmgo/serve.go:75 | `executor.New(cfg.ProjectDir)` |
| cmd/cmgo/serve.go:82 | `security.NewPolicyDir(cfg.ProjectDir, cfg.ClaudeDir)` (security Policy) |
| cmd/cmgo/doctor.go:26 | `executor.New(cfg.ProjectDir)` |
| internal/hookcmd/hookcmd.go:185 | `st.InsertEventsAndLink(h.sid, h.cfg.ProjectKey, ...)` |
| hookcmd.go:213, 216 | `ProjectDir` and `security.NewPolicyDir(h.cfg.ProjectDir, ...)` for routing |
| hookcmd.go:278 | `st.IndexBashOutput(h.cfg.ProjectKey, label, ...)` |
| hookcmd.go:325 | `st.CompactSession(h.sid, h.cfg.ProjectKey)` |
| hookcmd.go:350 | `capture.SessionStartRules(h.cfg.Home, h.cfg.ProjectDir)`, `SessionStartEvent(..., h.cfg.ProjectDir, ...)` |
| hookcmd.go:364, 367 | `st.SetSessionCC(..., h.cfg.ProjectKey, ...)` and `st.InsertEvents(..., h.cfg.ProjectKey, ...)` |
| hookcmd.go:426 | `capture.SessionStartEvent(src, h.cfg.ProjectDir, h.now)` |
| internal/mcpserver/intent.go:21, 26, 61 | `d.Store.Index(d.Cfg.ProjectKey, ...)` and `Project: d.Cfg.ProjectKey` |
| internal/mcpserver/search.go:143 | `project := d.Cfg.ProjectKey` |
| search.go:233, 255 | `SessionEventsForSearch(d.Cfg.ProjectKey, ...)` |
| search.go:265-266 | `memory.SearchAutoMemory(q, opts.Limit, d.Cfg.ProjectDir, d.Cfg.ClaudeDir)` (uses ProjectDir, not key) |
| internal/mcpserver/ctxstats.go:37 | `store.StatsQuery{Project: d.Cfg.ProjectKey}` |
| internal/mcpserver/stats.go:88 | `statJob{... project: d.Cfg.ProjectKey ...}` |
| internal/mcpserver/purge.go:104, 114, 119 | `PurgeSession(sessionID, d.Cfg.ProjectKey)`, `PurgeProject(d.Cfg.ProjectKey)` |
| internal/mcpserver/batch.go:196, 216 | `Index(d.Cfg.ProjectKey, ...)`, `formatBatchQueryResults(d.Store, d.Cfg.ProjectKey, ...)` |
| internal/mcpserver/fetchindex.go:216, 256 | `SourceByLabel(d.Cfg.ProjectKey, ...)`, `Index(d.Cfg.ProjectKey, ...)` |
| internal/mcpserver/executefile.go:54 | `fileSize(d.Cfg.ProjectDir, path)` |
| internal/memory/automemory.go:28, 49 | `ProjectSlug(projectDir)` and `filepath.Join(claudeDir, "projects", ProjectSlug(projectDir), "memory")` |
| internal/routing/route.go:14 | `ProjectDir` field in routing Deps (set at hookcmd.go:213) | `ProjectDir string // absolute project dir` |
| internal/tsimport/import.go:200 | `config.NormalizeProject(s.projectDir)` during TS import | `s.projectDir = config.NormalizeProject(s.projectDir)` |
| internal/store/search.go:124 | `args := []any{o.Project}` (search filter by project key) | (store layer) |
| internal/store/memory.go:41 | session event scan with `e.Project` | (store layer) |
| internal/store/stats.go:185, 195, 220 | `q.Project` in SQL (stats scope) | `ORDER BY linked_at DESC, rowid DESC LIMIT 1` with `q.Project` |

PR2 should not change any of this. The rename only changes which names the handlers use. The `ProjectKey` argument to `ctx_purge`'s `project:true` path is `purge.go:114`.

## Counts per area

| area | files | hits (non-test lines unless noted) |
|---|---|---|
| 0. tool handlers (being rewritten) | 9 | about 90 lines |
| 1. internal/routing | 4 | 15 in text.go plus 1 format.go, route/readguard/mcpready no names |
| 2. internal/compact, hookcmd | 2 | 1 pointer text (compact.go:77), 0 matcher names (hooks.go:10 has none) |
| 3. internal/install + skills | 2 Go + 5 SKILL.md | 0 install matchers, 0 permissions; skills: ctx-search 5, ctx-purge 4, ctx-doctor 1, ctx-stats 1, ctx-upgrade 0 old params (names unchanged) |
| 4. stats, store, doctor | 6 | 1 `rawTools` map (stats.go:156) plus 9 comments |
| 5. memory, capture | 4 | 2 directive/memory lines; capture 0 names (built-in only) |
| 6. testdata golden and KNOWN-DIFFS | 7 JSON + 4 MD | pretooluse 23 cases, tools 19 steps, search 36 cases (1 with contentType), hooks-strings 3, memory-directive 20, memory-autoinjection 1, hooks-capture 1; KNOWN-DIFFS: 5 pretooluse rows + purge/doctor strings |
| 7. tools/, bench/, CLAUDE.md, README | ~15 | gen.mjs 9, gen-hooks.mjs 4, gen-memory.mjs 3, audit py 9, driver.py 3, CLAUDE.md 1, README 6 |
| 8. config and callers | 1 + about 30 | 5 definitions, about 35 caller lines |
| live settings `~/.claude/settings.json` | 1 | 0 lines match `cmgo__ctx` |

Test files also name the old tools in about 30 Go test files (batch_test 14, fetchindex_test 15, executefile_test 11, purge_test 7, search_test 9, stats_test 15, floodguard_test 1, store/stats_test, cmd/cmgo/hook_exec_test 1, others). These will fail or need updating with the handlers. They were not listed one by one.

## Key findings for PR2

1. Golden files pin old names. `hooks-pretooluse.json` and `HOOKS-KNOWN-DIFFS.md` rows `pretooluse:25-30` name `ctx_execute_file` and `ctx_batch_execute`. Update the goldens and KNOWN-DIFFS in the same change, or the golden tests will fail.
2. `tools/golden-gen/*.mjs` generate those goldens from TS. Regenerate only by hand, as CLAUDE.md says, and never from `go test`.
3. `internal/store/stats.go:156` `rawTools` is keyed by old names. Old `tool_stats` rows keep old names, so lifetime raw-bytes sums and per-tool rows will split at the rename. Map the old names or accept the split.
4. The routing text (`internal/routing/text.go`) and the compaction pointer (`compact.go:77`) are user-facing strings. The routing text is the most visible: it tells Claude which tools to call, and the TS-derived `strings:*` golden cases pin it.
5. Skills (`internal/install/skills/*/SKILL.md`) carry the old params (`ctx-search` `limit`, `ctx-purge` `sessionId` and `scope`). They are embedded, so `cmgo install` must rerun to refresh them. Skill files with an unedited marker are overwritten; edited ones are left with a notice.
6. Hook matchers (`internal/install/hooks.go:10`) do not name any `mcp__cmgo__*` tool, so no hook matcher changes are needed. `mcp__cmgo__ctx_search` is only named in `internal/memory/directive.go:11` (the resume directive) and in the golden memory cases.
7. The live `~/.claude/settings.json` has no `cmgo__ctx` allow rule, so no permission rule needs a rename. `settings.local.json` does not exist.
8. `internal/install` writes no permissions; no change is needed there.
9. The `ctx_index` text in `memory/directive.go:92` already refers to a tool that does not exist in cmgo (TS text, pinned in golden `memory-directive.json`). It is a point to decide on, not a new breakage.
