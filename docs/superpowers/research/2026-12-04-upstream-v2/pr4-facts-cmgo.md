# cmgo current post-compaction / resume behaviour: fact report

Repo /Users/lang/GolandProjects/github.com/lang315/context-mode-go, branch upstream-v2-resume. All paths below are relative to it. Read-only research; no binary run.

## 1. SessionStart hook

Handler map: `internal/hookcmd/hookcmd.go:65-73` (`sessionstart` -> `sessionStart`). Registered by install with matcher "" (`internal/install/hooks.go:19`).

`sessionStart` (`hookcmd.go:344-367`):
- `block := routing.SessionStartLine` (:345). Exact text, `internal/routing/text.go:17` with `ToolPrefix = "mcp__cmgo__"` (`text.go:7`):
  `cmgo: for large output use mcp__cmgo__ctx_execute, mcp__cmgo__ctx_batch and mcp__cmgo__ctx_search (load them with ToolSearch).`
- source = `input.source`; missing or JSON null becomes `"startup"` (:346-349).
- `compact` or `resume` -> `sessionResume(src, block)` (:350-352).
- any other source (including `clear`, unknown): prints only `block` (:353), `evs` stays nil (:356), so `recordSession(st, nil)` (:366) writes the Claude Code pid and a session_meta upsert, but NO event rows. Test: `internal/hookcmd/hookcmd_test.go:286-290` (clear prints `sessionStartOut("")`).
- `startup`: prints `block`, then prunes guidance markers older than 7 days (`guidanceMaxAge`, :42, call :358) and records `capture.SessionStartRules(home, projectDir)` + `capture.SessionStartEvent` (:359). Directive is never added. Test `hookcmd_test.go:247-284`.

Output JSON form (`printSessionStart`, :380-384):
`{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":<JS-quoted context>}}\n`

`sessionResume` (:416-436): opens store, `st.SessionEvents(h.sid)` (all rows of the session, id order, `internal/store/events.go:132-139`), `context := resumeContext(src, block, evs)` (:426). Store-open or read error prints `block` alone and logs (:418-424). If `len(evs) > 0 && src == "compact"` it adds event `{Type:"resume_completed", Category:"session-resume", Priority:1, Data:"Session resumed from compact. Prior events loaded."}` (:428-431). Output is printed first (:432), then `recordSession` writes the cc pid, those events and `capture.SessionStartEvent(src, projectDir, now)` (:435), SourceHook "SessionStart" (:376). Note `resume_completed` is only for compact, not resume.

Fitting loop `resumeContext` (:401-414), `hookContextMax = 10000` (:395, comment :392-394: measured in Claude Code transcripts, largest kept 9,993, smallest saved 10,151; a longer one is saved to a file and the model sees a 2 KB preview):
```
ai := ""
if src == "compact" { if ai = memory.AutoInjection(evs); ai != "" { ai = "\n\n" + ai } }
for _, n := range []int{10, 5, 2, 1} {
    if c := block + memory.Directive(src, evs, n) + ai; hookio.JSLen(c) <= hookContextMax { return c }
}
return block
```
- Size measured in UTF-16 units (`hookio.JSLen`). The auto-injection is always included on compact and never shrunk by the loop; only `n` shrinks. If even n=1 does not fit, only `block` is returned (:413).
- With no events `Directive` returns "" (`directive.go:23-25`), context = block + ai (ai is "" with no events).

### Directive builder `internal/memory/directive.go`
`Directive(source, events, n)` (:22-99). Returns "" for no events. Source attr: `"continue"` for resume, `"compact"` for compact (:27-31). Per-item cut `cut(s, n)`: keep s if <= n UTF-16 units else first n-3 units + "..." (:120-125). `recent(xs, n)` keeps the last n (:198-200). Grouping `internal/memory/group.go:28-53` is by `Category` (user prompts: category `user-prompt`, :34-37).

Wrapper, exact (:33-35, 87-97):
```
\n<session_knowledge source="compact|continue">
\n<session_guide>
 ...sections...
\n</session_guide>
\n<session_search>
\nDetailed session data is indexed in context-mode FTS5 (source: "session-events").
\nUse mcp__cmgo__ctx_search(queries: [...], source: "session-events") when you need specifics.
\nDo NOT call ctx_index() — data is already indexed.
\n</session_search>
[compact AND last prompt non-empty only:]
\n<continue_from>Continue working on the last request. Do NOT ask the user to repeat themselves.</continue_from>
\n</session_knowledge>
```
(`searchTool = "mcp__cmgo__ctx_search"`, :11.) `<continue_from>` condition: `g.lastPrompt != "" && isCompact` (:94).

Section helpers: `text` writes `"\n## " + title + "\n" + body + "\n"` (:102-104); `list` writes `"\n## " + title` then `"\n- " + item` per item then `"\n"`, nothing when empty (:107-116).

Sections, in order (:36-86), with caps:
1. `## Last Request` (text): last `user-prompt` event data, `cut(…, 300)` (:36-38). Not capped by n.
2. `## Pending Tasks` (list): from `g.tasks()` (group.go:72-103), all pending items, NOT capped by n and not cut. Pairs creates with updates by ascending numeric taskId; done = status completed/deleted/failed; done list is discarded (:39-40).
3. `## Key Decisions` (list): category `decision` events (types `decision`, `decision_question`), last n, each cut to 150 (:41).
4. `## Files Modified` (text): unique basenames from ALL category `file` events (file_read, file_edit, file_write, file_glob, file_search all included; group.go:41-51: strips " in " prefix part, basename, skips empty or containing "*"), last n, joined ", " (:42-44).
5. `## Unresolved Errors` (list): category `error` events, last n, cut 150 (:45). No resolution logic anywhere (see section 3).
6. `## Git` (text): unique data of category `git` events (git, git_commit), last n, each cut 150, joined ", " (:46-51).
7. `## Project Rules` (text): `ruleParents` of category `rule` (skips type `rule_content`; last two path segments; unique), last n, joined ", " (:52-54; ruleParents :172-185).
8. `## Subagent Tasks` (list): current-leg `subagent` events, last n, cut 120 (:55-56).
9. `## Subagent Tasks (earlier session — not current)` (list): events with `ID < last session_start event id` (group.go:58-67), last n, cut 120 (:57).
10. `## Skills Used` (text): unique skill data, last n, joined ", " (:58-60).
11. `## Environment` (text): `cwd: <last cwd event data>` line (not capped) then last n `env` events cut 150, joined "\n" (:61-63; environment :189-195). Category `env` includes `worktree` type events ("entered worktree: ...").
12. `## Session Intent` (text): last `intent` event data (:64-66).
13. `## User Role` (text): last `role` event data (:67-69). Not cut.
14. `## Plan Mode` (list): only if any `plan` events. Lines (:70-86): `Status: APPROVED AND EXECUTED` + `The plan was approved and executed. Do NOT re-enter plan mode or re-propose the same plan.`; or `Status: REJECTED BY USER` + `The user rejected the previous plan. Ask what they want changed before re-planning.`; or active (last plan event plan_enter / plan_file_write) `Status: ACTIVE (in planning phase)` [+ `Plan file has been written. Awaiting user approval via ExitPlanMode.`]; else `Status: COMPLETED` + `The plan has been executed. Do NOT re-enter plan mode or re-propose the same plan.`

Categories written but NOT read by Directive: `goal`, `blocked-on`, `redirect`, `rejected-approach`, `compaction`, `session`, `session_start`, `session-resume`, `file` types beyond basename, `cwd` except last. (`goal` and `blocked-on` appear in no directive section.)

Fixed overhead of wrapper text without sections is ~480 chars (computed from the strings above; not measured by a test).

### AutoInjection `internal/memory/autoinject.go`
Compact only (hookcmd.go:402-407). `AutoInjection(events)` (:14-60). Reads only the event slice (no files). Picks last `role`, all `decision` data, unique `skill` data, last `intent` (:18-29). Budget 500 tokens, token = (JSLen+3)/4 (:32-36). Parts in order:
- `<behavioral_directive>\n` + first 400 units of role data + `\n</behavioral_directive>` (:37-39)
- `<rules>\nFollow these decisions:\n` + last 5 decisions as `- ` + first 100 units + `\n</rules>` (:40-48)
- `<active_skills>\nRe-invoke if relevant: ` + last 10 unique skills joined ", " + `\nTo reload: call the Skill tool with the skill name.\n</active_skills>` only if budget > 50 (:49-52)
- `<session_mode>` + intent data + `</session_mode>` only if budget > 20 (:53-55)
Returns "" when no parts; else `<session_state source="compaction">\n\n` + parts joined "\n\n" + `\n\n</session_state>` (:56-59). Appended after the directive as `"\n\n" + ai` (hookcmd.go:405). Max size is about 500 tokens (~2,000 units) by construction.

Despite CLAUDE.md saying "compact also adds the auto-memory injection", `AutoMemoryFiles` (`internal/memory/automemory.go:37-57`: `<projectDir>/CLAUDE.md`, `<claudeDir>/CLAUDE.md`, `<claudeDir>/projects/<slug>/memory/*.md`, each regular file <= 1,000,000 B, :12) is NOT used by SessionStart. Its only caller is ctx_search timeline (`internal/mcpserver/search.go:410`). The "auto-memory injection" in the SessionStart path is `AutoInjection` (events-derived).

## 2. PreCompact and CompactSession

`preCompact` (`hookcmd.go:326-337`): prints `{}\n` first, opens store, calls `st.CompactSession(h.sid, h.cfg.ProjectKey)`.

`Store.CompactSession` (`internal/store/memory.go:55-77`), one transaction:
- counts `count(*)` and `count(CASE WHEN category = 'file' ...)` for the session (:61-64); n == 0 returns without writing anything (:65-67).
- inserts event `{Type:"compaction_summary", Category:"compaction", Priority:1, Data: fmt.Sprintf("Session compacted. %d events, %d files touched.", n, files)}` via `insertEvents` (same dedup and cap), SourceHook "PreCompact" (:68-72).
- `UPDATE session_meta SET compact_count = compact_count + 1` (:73).
Nothing else is recorded (no snapshot of state). Test: `cmd/cmgo/hook_memory_exec_test.go:28-32`, `hookcmd_test.go:426`.

Event-store rules used by every writer (`internal/store/events.go`): `MaxEventsPerSession = 1000` (:31), dedup window 5 rows same (type, data_hash) (:32, query :89-91), `MaxEventData = 32 << 10` bytes (:33), eviction at cap: victim = highest priority number, oldest id; new event dropped if victim priority < new priority (:98-112). `data_hash` = sha256 hex first 16 upper (:38-41). Retention const `SessionRetention = 7 days` (:34).

## 3. Event capture (`internal/capture`)

Event struct `store.Event{Type, Category, Priority, Data, BytesAvoided}` (`events.go:13-18`); helper `ev(typ, cat, prio, data)` (`capture/tools.go:21-23`). Stored row also gets session_id, project, data_hash, source_hook, created_at (insert `events.go:116-118`).

Which hook writes what (source_hook value):

PostToolUse (`hookcmd.go:232-238`; extractors order `capture/capture.go:15-18`; matcher `install/hooks.go:10`: Bash|Read|Write|Edit|NotebookEdit|Glob|Grep|TodoWrite|TaskCreate|TaskUpdate|EnterPlanMode|ExitPlanMode|Skill|Agent|AskUserQuestion|EnterWorktree):
| type | category | prio | data | file:line |
|---|---|---|---|---|
| rule | rule | 1 | file path (Read of a rule-like path) | tools.go:54 |
| rule_content | rule | 1 | file text (`file.content` of response, else response text) | tools.go:56, 77-86 |
| file_read | file | 1 | file_path | tools.go:59 |
| file_edit | file | 1 | file_path (Edit) / notebook_path (NotebookEdit) | tools.go:61,63 |
| file_write | file | 1 | file_path | tools.go:65 |
| file_glob | file | 3 | pattern | tools.go:67 |
| file_search | file | 3 | `<pattern> in <path>` | tools.go:69-70 |
| cwd | cwd | 2 | first `cd` target in Bash command; or git -C dir | tools.go:108, git.go:77 |
| git | git | 2 | op label (checkout->"branch", commit, merge, rebase, stash, push, pull, log, diff, status, branch, reset, add, cherry-pick, tag, fetch, clone, worktree) | git.go:84, ops :18-40 |
| git_commit | git | 2 | commit message | git.go:81 |
| env | env | 2 | Bash command matching env patterns, `export X=` values masked `export X=***` | tools.go:112-152 |
| task / task_create / task_update | task | 1 | JSON.stringify(tool_input) of TodoWrite / TaskCreate / TaskUpdate | tools.go:157-167 |
| plan_enter | plan | 2 | "entered plan mode" | plan.go:21 |
| plan_exit | plan | 2 | "exited plan mode" + allowed prompts etc | plan.go:23, 43-60 |
| plan_approved | plan | 1 | "plan approved by user" (response contains "approve") | plan.go:26-27 |
| plan_rejected | plan | 2 | "plan rejected: " + response (contains rejected/decline/denied) | plan.go:28-29 |
| plan_file_write | plan | 2 | "plan file: <basename>" (Write/Edit under .claude/plans/) | plan.go:32-35 |
| skill | skill | 2 | skill name | tools.go:175 |
| subagent_launched | subagent | 3 | "[launched] " + prompt (response empty) | tools.go:187 |
| subagent_completed | subagent | 2 | "[completed] " + prompt + " → " + response text | tools.go:185 |
| decision_question | decision | 2 | `Q: <question> → A: <answer>` or `answer: <answer>` | decision.go:27-31 |
| worktree | env | 2 | "entered worktree: <name|unnamed>" | tools.go:195 |

PreToolUse (`hookcmd.go:199-226`, `routing/format.go:77-86`; matcher "Bash|WebFetch|Agent"):
- type = redirect type string, category `redirect`, prio 2, data `<tool>: <summary>`, BytesAvoided set (:80).
- `rejected` / `rejected-approach` / 2 / `<toolName>: <reason>` (:83).

PostToolUseFailure (`hookcmd.go:295-298`; `capture/session.go:18-31`): one event `error_tool` / `error` / prio 2 / data = payload `error` string, else compact JSON of `tool_response`, else compact JSON of whole payload (tool name NOT included). Same matcher as PostToolUse.

UserPromptSubmit (`hookcmd.go:300-306`; `capture/user.go:18-33`): nil for blank or prompt starting `<task-notification>`, `<system-reminder>`, `<context_guidance>`, `<tool-result>` (:13, 23-26). Else `user_prompt` / `user-prompt` / 1 / raw prompt (:28), then in order:
- `plan_enter`/plan/2 for `/plan` (user.go:38-52)
- `decision`/decision/2 = whole prompt when: no `?`-like char, has a letter, has a clause separator `[,;，；、،]`, and 15..500 code points (:73-79)
- `role`/role/3 (persona/directive prefixes, <=120 chars first clause) (:103-139)
- `intent`/intent/4 data "investigate" (has `?`) or "implement" (letter and < 60 code points) (:142-154)
- `goal`/goal/4 for `/goal ...` or `goal:`/`objective:` (:157-167)
- `blocker_resolved`/`blocked-on`/2 (✓✔✅☑🎉 or `fixed:`/`resolved:` prefix) else `blocker`/`blocked-on`/2 (Error:/Exception:/Traceback/stack-frame) (:170-178)

Stop (`hookcmd.go:309-322`; `capture/session.go:35-41`): `turn_end` / `session` / 1 / `{"stop_hook_active":<bool>,"last_assistant_message":<first 2000 units quoted | null>}`. Prints `{}\n`.

SessionStart: `rule`+`rule_content` (rule/1) for each non-blank CLAUDE.md among ~/.claude/CLAUDE.md, <project>/CLAUDE.md, <project>/.claude/CLAUDE.md (session.go:48-62); `session_start` / `session_start` / 1 / `{"source":...,"project_dir":...,"started_at":<unix>}` (session.go:65-68; written for startup, compact, resume, not clear); `resume_completed` / `session-resume` / 1 (hookcmd.go:429).

PreCompact: `compaction_summary` / `compaction` / 1 (store/memory.go:68).

### decision.go / AskUserQuestion specifics
- `decisionEvents` (`capture/decision.go:13-32`): tool must be `AskUserQuestion`; question = `questions[0].question` (first question only) (:17-25); answer from `answerText(resp, question)` (:37-67): `answers[question]` if a non-empty string/array, else all non-empty answer values joined `" | "`; a non-JSON response gives "". One event, `decision_question`, prio 2. Only the FIRST question is captured.
- There is NO rule that maps a user prompt equal to an offered option label to a decision. `decision.go` never reads `options`/labels, and `userDecision` (`user.go:73-79`) is a pure shape test on the prompt (no `?`, has letter, has clause separator, 15-500 code points) with no memory of any earlier question or option list. A short reply such as an option label (< 15 code points or without a separator) yields `user_prompt` (+ possibly `intent` "implement" if < 60 code points) and no `decision` event.

### Errors
- Only error event type: `error_tool` / `error` (`capture/session.go:30`), written only by PostToolUseFailure. No code anywhere marks an error resolved, removes it or links it to a later success. The directive heading is `## Unresolved Errors` (directive.go:45) and prints the last n error events regardless of later activity. The only "resolved" notion is `blocker_resolved` in category `blocked-on` (user.go:172), which no directive section reads.
- A Bash command that fails is not captured by PostToolUse (no extractor reads exit status); errors reach the store only via the PostToolUseFailure hook.

### Bash compaction (`internal/compact/compact.go`, `hookcmd.go:244-293`, `internal/store/bashcompact.go`)
- Only `tool == "Bash"`, main session (no `agent_id`/`agent_type`), `tool_input` present (hookcmd.go:245).
- Threshold `compact.MinBytes` (compact.go:30-36): env `CMGO_BASH_COMPACT_MIN_BYTES`, int 1-30000, default `DefaultMinBytes = 5120` (:16), 0 = off.
- Skip conditions (hookcmd.go:253-266): `isImage` true; `len(output) <= threshold` OR `len(output) > compact.MaxBytes`; empty `tool_use_id`; command contains `compact.FullMarker` = `# cmgo:full` (compact.go:18); `routing.ReadsFiles(command)` (sed, cat, head, tail, nl, tac, bat, less, git diff, git show; routing text :1551-1580); `!routing.MCPReady(runDir)`; or compact text not smaller than output (:273-276).
- `MaxBytes = 30000` (compact.go:17), comment: "Claude Code spills a larger Bash result to a file itself". Spec reason: `docs/superpowers/specs/2026-10-27-cmgo-bash-compact-design.md:9` ("Claude Code already spills a Bash result over about 30,000 characters to a file with a 2,000-character preview, so the gap is 5-30 KB") and :37.
- Label: `"bash:"+id` where id = `tool_use_id` (hookcmd.go:284). Stored through `Store.IndexBashOutput(k, label, raw, ChunkPlainText(output, 20), returned, kept)` (bashcompact.go:19-50): replaces source with same (project, worktree, label), inserts source without vocabulary, raw text in `source_text`, one `tool_stats` row (`server_id 'hook'`, tool `bash-compact`, window = session id) and `stats_totals`. `Key{Project, Worktree, Session}` (hookcmd.go:283). `BashSourceRetention = 48h` (bashcompact.go:11).
- Replacement text `compact.Text` (compact.go:68-99): first 1024 B at line boundary (`edgeBytes`, :20), blank line, `[cmgo: %.1f KB, %d lines; the middle is kept out of context.` then one of `]\n` / ` 1 line matches error|fail|panic|warn:]\n` / ` %d lines match error|fail|panic|warn:]\n` / ` %d lines match error|fail|panic|warn (first 20 shown):]\n`; up to 20 matching lines (`maxMatches`, each cut 200 B); `...\n`; last 1024 B; blank line; pointer.
- Handle line (`HandleLine`, compact.go:52-58): `ctx_search({queries:[<JS-quoted intent>], source:<JS-quoted handle>}) (<N> B); queries:[""] is in order.` Intent over 256 B (`intentMaxBytes`, :48) becomes `...`. Intent = trimmed `tool_input.description`, else first line of command (hookcmd.go:267-270). Handle = `store.SourceHandle(sid)` (`s<base36 id>`).
- `Pointer` (compact.go:61-63) = handle line + ` Verbatim: re-run the command with "# cmgo:full" at the end.`
- Output JSON (hookcmd.go:290-291): `{"hookSpecificOutput":{"hookEventName":"PostToolUse","updatedToolOutput":{"stdout":<text>,"stderr":"","interrupted":<bool>,"isImage":false}}}`.

## 4. Store schema (`internal/store/store.go`)

`migrations` slice at :46; `migrate` sets `PRAGMA user_version = len(migrations)` (:293). Current schema version = 7 migrations (entries start at lines 47, 65, 90, 119, 122-ish cap update, rename, 141). `SchemaVersion()` returns `PRAGMA user_version` (`store/health.go:10-11`); tests compare to `len(migrations)`. Entries: 1 core (meta, sources, chunks, chunks_trigram, vocabulary); 2 session_meta + session_events (:65-88); 3 tool_stats, stats_totals, session_meta cc_pid/linked_at, indexes (:90-117); 4 `tool_stats.unmeasured_calls` (:119); 5 kept cap; 6 tool rename to v2 names; 7 sources rebuild (:141-).

session_meta (:65-72 plus :112-114): `session_id TEXT PRIMARY KEY, project TEXT NOT NULL, started_at TEXT NOT NULL, last_event_at TEXT NOT NULL, event_count INTEGER NOT NULL DEFAULT 0, compact_count INTEGER NOT NULL DEFAULT 0, cc_pid INTEGER NOT NULL DEFAULT 0, linked_at TEXT NOT NULL DEFAULT ''`. Index: `session_meta_cc ON session_meta(cc_pid, project, linked_at)` (:114).

session_events (:73-85): `id INTEGER PRIMARY KEY, session_id TEXT NOT NULL, project TEXT NOT NULL, type TEXT NOT NULL, category TEXT NOT NULL, priority INTEGER NOT NULL, data TEXT NOT NULL, data_hash TEXT NOT NULL, source_hook TEXT NOT NULL, bytes_avoided INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL` (UTC 'YYYY-MM-DD HH:MM:SS', second resolution; `datetime('now')`, events.go:117). Indexes: `session_events_session(session_id, id)` :86, `session_events_project(project, id)` :87, `session_events_evict(session_id, priority, id)` :88, `session_events_redirect(bytes_avoided) WHERE category = 'redirect'` :117.

sources (final form, migration 7, :141-151): `id INTEGER PRIMARY KEY AUTOINCREMENT, project TEXT NOT NULL, worktree TEXT NOT NULL DEFAULT '', session_id TEXT NOT NULL DEFAULT '', label TEXT NOT NULL, chunk_count INTEGER NOT NULL, code_chunk_count INTEGER NOT NULL, indexed_at TEXT NOT NULL DEFAULT (datetime('now')), UNIQUE (project, worktree, label)`. Index `sources_label ON sources(project, label, id)` (:156). Also `source_text(source_id INTEGER PRIMARY KEY, body TEXT NOT NULL)` (:157) and trigger `sources_text_ad` deleting source_text on source delete (:159-). Sources are replaced by (project, worktree, label) (`store/index.go:16-22`).

How sources record session_id: `store.Key{Project, Worktree, Session string}` (`store/index.go:14`); `insertSource` writes `INSERT INTO sources (project, worktree, session_id, label, ...) VALUES (?, ?, ?, ...)` with `k.Session` (`index.go:164-165`). In the MCP server `Deps.key()` (`mcpserver/server.go:51-53`) sets Session from `d.session()` (:35-48): the injected `Session` func, else `Store.CurrentSession(ccPID, projectKey)` (session linked to the Claude Code pid via session_meta.cc_pid/linked_at), "" when unknown. In the hook, Session = hook `h.sid` (hookcmd.go:283). Session id resolution in hooks: transcript_path UUID, else `session_id`, else `CLAUDE_SESSION_ID`, else `pid-<ppid>` (`hookio/input.go:34-47`).

## 5. ctx_search session-memory paths (`internal/mcpserver/search.go`)

Description text mentions (:29): "Results from the current session rank first. Set `sort` to `timeline` for oldest-first order across this session, prior sessions and Claude memory files, paged with `after`; ... Set `source` with queries `[\"\"]` to read that source whole".
Constants: `searchReplyHits = 5`, `searchPageSize = 20` (:16-17), `sessionEventsSource = "session-events"` (:43; comment :40-42: "cmgo answers it from the events table, not an indexed dump; PR 4 replaces the directive that names it"), `snippetMaxBytes = 800` (batch.go:25), `outputCap = 16384` (strict.go:18). Fields: scope enum session|worktree|project, sort enum relevance|timeline (:32-35).

Routing in `answer()` (:106-130): if `source != "session-events"` the source is resolved with `ResolveSource`; then `sort == "timeline"` -> `timeline()`; else a resolved source with no queries -> card; else `hasSource && pick == nil` (i.e. source "session-events", or a name that resolves to nothing) -> `sessionEvents()`; else relevance. Note: any unresolved source name, not just "session-events", falls to `sessionEvents()` (:125-126; `pick` stays nil only if... `s.pick = &p` is set for every non-session-events source at :118, so in practice only "session-events" reaches it; derived from code, not tested).

`sessionEvents()` (:203-217): for each query, `Store.SessionEventsForSearch(s.k.Project, q, "", offset+5+1)` (`store/memory.go:15-33`): rows of the PROJECT (all sessions; `scope` and session are ignored), each whitespace-separated term must match `data LIKE %t%` or `category LIKE %t%` (ASCII case-insensitive, `\` escaped), newest first (`ORDER BY id DESC`), no priority or type filter, `source` arg "" so no category filter. Hit line: `<category> #<event id>: <data capped 800 B>`, 5 per query, `More:` paging with `offset` (:219-282).

`timeline()` (:408-451): when `scope != "session"` and no source, adds the memory files from `memory.AutoMemoryFiles` as rows labelled `memory <label>` (:409-414). `Store.Timeline(k, scope, label, after, 20, mem)` (`store/timeline.go:35-83`): session_events rows of the project (`WHERE project = ? AND ms(created_at) > after`; with `scope == "session"` also `session_id = k.Session`) ordered by created_at, id, labelled by category with `#<event id>`; plus sources in scope (text = first chunk) unless source == "session-events"; plus mem rows when no source. Sorted oldest first, page = 20 rows extended to end of timestamp group, `more: ctx_search({queries:[...], scope:"...", sort:"timeline", after:<ms>})` line. Line format `[<ISO ts .000Z>] <label>[ #<seq>] <first line of text>` (:454-461). Queries are ignored in timeline mode (comment :406-407). Event timestamps have 1 s resolution so many events share a group. Errors: `Invalid argument offset. Fix: drop offset; page a timeline with "after".` (:96) and `Invalid argument after. Fix: drop after, or pass sort:"timeline".` (:99).

Tests: `internal/mcpserver/search_test.go:303-337` (timeline and session-events cases), `store/timeline_test.go`, `store/memory_test.go`.

## 6. Tests and goldens pinning the directive

Would break (fail) if the directive/auto-injection output is replaced:
- `internal/memory/golden_test.go`: `TestGoldenDirective` (:100-108) compares `Directive(c.Source, events, math.MaxInt)` byte for byte with `expected` in `testdata/golden/memory-directive.json`; `TestGoldenAutoInjection` (:110-116) with `testdata/golden/memory-autoinjection.json`; `knownDiffs()` map of 10 case IDs (:63-76) and `checkKnownDiffs` (:80-98) fail if a listed difference goes away or an unlisted one appears; `loadGolden` requires `tsCommit == "a5e6dd31"` (:55).
- `testdata/golden/MEMORY-KNOWN-DIFFS.md`: fixes `user-prompt`, `leg-boundary`, `no-mcp-data`, "order by id" (:25-30); size cap section naming `n` (:32-39) and `sessionstart:context-cap`; case table (:46-57). Must be updated in the same change (CLAUDE.md rule).
- `tools/golden-gen/gen-memory.mjs` (293 lines; run by hand, imports TS `hooks/session-directive.mjs` and `hooks/auto-injection.mjs`, namer `mcp__cmgo__`); produces the two memory-*.json files. Not run by `go test`.
- `testdata/golden/HOOKS-KNOWN-DIFFS.md:44` row `sessionstart:context-cap` (10,000 units; last 10/5/2/1 items; git/env cut 150; only SessionStart line if none fits); :39 `strings:routing-blocks` (SessionStart prints one line); :43 `posttooluse:bash-compact`. `internal/hookcmd/hookcmd_test.go:557-600` (`TestHookSessionStartCompactFitsHookLimit`) reads HOOKS-KNOWN-DIFFS.md and requires the `sessionstart:context-cap` string (:597-599).
- `internal/memory/directive_test.go` (TestDirectiveNoEvents :9, SourceAttribute :15, CutCountsUTF16Units :26, CapsListSections :43), `group_test.go` (:20,35,51,72), `autoinject_test.go` (:8,17), `automemory_test.go` (only matters if AutoMemoryFiles changes).
- `internal/hookcmd/hookcmd_test.go`: `TestSessionStartLine` :232 (contains `memory.Directive("compact", evs, 10)`), `TestHookSessionStartStartup` :247, `TestHookSessionStartOtherSources` :286 (clear/resume/compact with no events), `TestHookSessionStartCompact` :324 (expects `memory.Directive("compact", evs, 10) + "\n\n" + ai`, and rows `resume_completed` + session_start), `TestHookSessionStartResume` :344, `TestHookSessionStartCompactFailOpen` :357, `TestHookPreCompact` :426, `TestHookSessionStartCompactFitsHookLimit` :557 (asserts additionalContext <= 10000 units, contains `## Last Request\nfix the login bug`, `<continue_from>`, `decision 199`). Most use the `memory.*` functions directly, so they follow a replacement only if the replacement keeps those function names/signatures; the three literal-string asserts at :597 do not.
- `cmd/cmgo/hook_memory_exec_test.go:28-47`: end-to-end binary test; expects `routing.SessionStartLine + memory.Directive("compact", evs, 10) + "\n\n" + memory.AutoInjection(evs)` and substring `<session_knowledge source=\"compact\">` (:47).
- `bench/hook-latency.py:183`: check lambda requires `<session_knowledge source=\"compact\">` in the sessionstart compact output.
- `internal/mcpserver/search.go:40-42` comment and `search_test.go:337` (`source:"session-events"`) depend on the directive's `<session_search>` pointing at that source name; `internal/store/timeline.go:31,39` and `memory.go` hard-code the `"session-events"` name too.
- `internal/tsimport/import.go`, `import_test.go`, `cmd/cmgo/import.go`, `cmd/cmgo/import_test.go:174,179`: skip imported TS sources labelled `session-events` (unrelated to the directive text).
- `testdata/golden/hooks-strings.json` / `routing/golden_test.go`: routing-blocks only; SessionStartLine itself is checked in `hookcmd_test.go:232`.

## 7. Stats and bench that touch the directive or resume

- "memab": no occurrence of `memab` (case-insensitive) in the repo outside `.git` (grep over all files). Not determined what it refers to.
- `bench/hook-latency.py` (docstring :9-10): "precompact and sessionstart compact cases run against a session pre-filled to 1000 events (the per-session cap) through the hook itself"; `LIMIT_MS, WORKERS, MEM_EVENTS, MEM_SID = 10.0, 4, 1000, "bench-mem"` (:32); `fill_session` (:70-86) records 1000+100 fires (a prompt every 4th, Read captures otherwise) and requires exactly 1000 rows; cases `precompact (1000 events)` (:179-180) and `sessionstart compact (1000 events)` (:181-183), plus `sessionstart startup` (:176-178). Limit p95 <= 10 ms; bash compact case has own `COMPACT_LIMIT_MS = 25.0` (:33). Statusline case uses `STAT_SESSIONS, STAT_EVENTS = 100, 500` (:34, 240).
- `ctx_stats` report line `Session memory  ·  %d events  ·  %d compactions` (`internal/stats/report.go:81`) from `session_meta.event_count`/`compact_count` (`store/stats.go:235`); project line `...  ·  %d sessions  ·  %d events` (report.go:90-91). The report also has per-category counts (report.go:`Categories`). None measure directive size.
- Statusline (`internal/hookcmd/statusline.go:15-58`, `internal/stats`): reads session kept/total bytes and lifetime kept from `tool_stats`/`stats_totals`; requires user_version >= 3 (:49). Does not read the directive or resume.
- `bytes_avoided` on redirect events feeds the statusline (migration 3 comment, store.go:115-117).
- Bash-compaction stats: `tool_stats` tool `bash-compact` (`store/bashcompact.go:7`).
- Footprint/idle-writes/no-node benches (`bench/footprint.py`, `idle-writes.py`, `no-node.py`) do not touch resume.

## 8. PostToolUse Bash path: tool_response fields

`postToolUse` (`hookcmd.go:232-238`): reads `tool_name`, `tool_input` (object), `tool_response` raw (:235). Runs `compactBash` first, then `capture.PostToolUse(tool, input, resp, home)` on the ORIGINAL response, joining errors (:237).

`compactBash` reads from `tool_response` as an OBJECT (`h.in.Object("tool_response")`, :249; if not an object it returns): `isImage` (bool, :253), `stdout` (string, :256), `stderr` (string, :257), `interrupted` (bool, :289, echoed back). Other input fields: `tool_input.command` (:262), `tool_input.description` (:267), top-level `tool_use_id` (:263), `agent_id`/`agent_type` (:245).
`output = compact.Output(stdout, stderr)` (stdout, "\n", stderr when both non-empty; compact.go:40-45).

persistedOutputPath / persistedOutputSize: NOT read anywhere in Go code. `grep -i persisted` finds matches only in `docs/superpowers/research/2026-12-04-upstream-v2/pr2-facts-upstream.md` and `gap-hooks.md` (the latter at :56-60 describes upstream H5 "Persisted-Bash output read and indexed whole" as a gap and :168 lists as open "Whether Claude Code 2.1.x today still sends persistedOutputPath/persistedOutputSize in tool_response for Bash"). cmgo's design instead skips outputs over 30,000 B (compact.go:17, hookcmd.go:259) leaving Claude Code's own spill untouched, and `capture` stores no Bash output.

Capture's use of `tool_response` (`capture/js.go:69-77`): `responseText` = the string itself if a JSON string, else compact JSON of the value, "" for absent/null. Used by plan (approve/reject detection), subagent completed text, AskUserQuestion answers, Read rule_content (`file.content`).

## 9. MCP tool registration (`internal/mcpserver/server.go`)

`New(d, version)` (:59-73) builds `mcp.NewServer(&mcp.Implementation{Name:"cmgo", Version:version}, &mcp.ServerOptions{Instructions: serverInstructions})` and registers, in this order: `registerExecute` (:64), `registerBatch` (:65), `registerSearch` (:66), `registerIndex` (:67), `registerPurge` (:68), `registerStats(s, d, version)` (:69), `registerDoctor(s, d, version)` (:70), `registerUpgrade` (:71). Tool names: ctx_execute, ctx_batch, ctx_search, ctx_index, ctx_purge, ctx_stats, ctx_doctor, ctx_upgrade = 8 tools. The doc comment at :55 says "all nine tools" (stale; 8 registered). `serverInstructions` const at :57.

`Deps` (:17-32): Cfg, Store, Exec, Policy, Fetch, Now, Stats (*StatsRecorder), Binary, Session func, private scratch cache. `d.key()` :51, `d.session()` :35.

Pattern of an existing read-only tool, `ctx_stats` (`internal/mcpserver/ctxstats.go`):
- `var statsSpec = toolSpec{Name, Desc, Fields}` (:13-17). `Desc` must start with ``Example: `ctx_stats({})`. Required: none.\n`` (its first backtick span is the example call; `strict.go:48-52`).
- `registerStats` (:21-39): `s.AddTool(&mcp.Tool{Name, Title, Description: statsSpec.Desc, InputSchema: statsSpec.inputSchema(), Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: new(bool), IdempotentHint: true, OpenWorldHint: new(bool)}}, handler)`.
- Handler: `if _, line := statsSpec.check(req.Params.Arguments); line != "" { res := reply(line, true); d.Stats.Record(d, statsSpec.Name, 0, res); return res, nil }`, then work, then `res := statsTool(d, version); d.Stats.Record(d, "ctx_stats", 0, res); return res, nil`.
- Results built with `TextResult(text, isErr)` / `ErrorResult(format, ...)` (`result.go:12-27`); `reply` is used in search.
- `ctx_search` (`search.go:46-60`) is the same pattern with `searchSpec`, `Annotations{ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: new(bool), OpenWorldHint: new(bool)}` and `d.Stats.Record(d, "ctx_search", 0, res)`.
- Stats recording: `StatsRecorder.Record(d, tool, raw, res)` (`mcpserver/stats.go:72-74`) queues a job; `bytes_returned` = summed UTF-8 length of text content; `bytes_kept = min(max(0, raw - returned), MaxKeptPerCall=30000)` (:88, :65); nil recorder, full queue (256, :18) or closed recorder drops silently; a result with `InputRequests != nil` is not recorded (:79). A read-only tool that returns events text passes raw 0, so kept = 0. Rows land in `tool_stats` keyed (server_id, tool, window) via `AddToolStatExec` (:56).
- Tests that enumerate tools: `internal/mcpserver/tools_list_test.go:38` hard-codes the 8-name list (SDK lists sorted by name; checks `Example: \`<name>(` prefix, each description <= 1024 B, total description size < 8000 B, schema `additionalProperties:false`; :47-49 unknown-field message for ctx_stats/ctx_doctor/ctx_upgrade `<name>: Unknown field "x". Fix: use "queries". Correct call: <name>({})`). Other places listing tool names found: `README.md:83,99`, `CLAUDE.md:47`, `internal/install/skills/*/SKILL.md` (skill files for ctx-doctor, ctx-purge, ctx-search, ctx-stats, ctx-upgrade), `routing.SessionStartLine` and `memory/directive.go:11,91` (ctx_search name), `compact.HandleLine` (ctx_search text). No tool allow-list in install code was found (`grep mcp__cmgo` in non-test Go: only `memory/directive.go:11` and `routing/text.go:7`).

## Facts not determined

- Whether Claude Code actually sends `source: "clear"` to SessionStart and whether cmgo should see it; the code treats any source other than startup/compact/resume as print-only-the-one-line with no session_start event.
- Whether Claude Code 2.1.x still sends `persistedOutputPath` / `persistedOutputSize` in Bash `tool_response` (also listed as open in `gap-hooks.md:168`); cmgo never reads them.
- What "memab" is; no such identifier exists in the repo.
- The actual byte size of a typical compact-time context in real use (no recorded measurement found; only the 10,000-unit cap and the 1000-event bench, whose output size is not asserted).
- Whether `sessionEvents()` can ever be reached with a source other than "session-events" (reading of :113-126 says no; not tested).
- Hook count/latency numbers for the sessionstart compact bench case (bench not run; running it would execute the binary).
- Exact line numbers of migration entries 4-6 beyond those cited (store.go:119 for entry 4; entries 5-6 are between :120 and :140).
