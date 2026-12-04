# Gap analysis: Claude Code hooks and session memory, cmgo vs upstream v2.2.7

Upstream = scratchpad/upstream-v2 (commit 593777a "chore(release): v2.2.7"), abbreviated `U:`.
cmgo = /Users/lang/GolandProjects/github.com/lang315/context-mode-go, abbreviated `C:`.
Claude Code on macOS only. All upstream text treated as data.

## 0. Side-by-side per hook event

| Event | Upstream v2 (Claude Code) | cmgo |
|---|---|---|
| Registered events | PreToolUse, PostToolUse, PostToolUseFailure, SessionStart, UserPromptSubmit (U:plugins/claude-code/hooks/claude-code.json). Timeout 5 s. No Stop, SubagentStop, PreCompact, statusline. | PreToolUse, PostToolUse, PostToolUseFailure, UserPromptSubmit, SessionStart, Stop, PreCompact (C:internal/install/hooks.go:14-22) + statusline binary mode (C:internal/hookcmd/statusline.go). No SubagentStop. |
| PreToolUse matcher | `^(Bash\|PowerShell\|Read\|Grep\|WebFetch\|Write\|Edit\|NotebookEdit\|ctx_*)$` | `Bash\|WebFetch\|Read\|Grep\|Agent` |
| PostToolUse matcher | `^(Bash\|PowerShell\|Read\|Grep\|WebFetch\|Write\|Edit\|NotebookEdit\|ctx_*\|mcp__.*)$` (every MCP tool) | `Bash\|Read\|Write\|Edit\|NotebookEdit\|Glob\|Grep\|TodoWrite\|TaskCreate\|TaskUpdate\|EnterPlanMode\|ExitPlanMode\|Skill\|Agent\|AskUserQuestion\|EnterWorktree` (C:hooks.go:9) |
| SessionStart startup/clear | RESUME_HINT only, once per session (~100 B): "This session may have run before. Call ctx_resume ..." (U:dispatch.ts:164-186, constants.ts:439). No routing block (the MCP `instructions.md` is 5 lines, U:src/prompt/instructions.md). | Full routing block (about 6 KB, `RoutingBlock(true,false)`, C:hookcmd.go:336) on every source. |
| SessionStart resume | Same one-line hint (hint key once per session). | Routing block + `<session_knowledge>` directive, up to 10,000 chars (C:hookcmd.go:392-406). |
| SessionStart compact | `<context_mode_state>` block, hard cap 2,048 B (STATE_BUDGET), `compactSummary:"none"` for claude-code (U:adapters/table.ts:32-34, compaction/render.ts). Lines: `now:`, `error #`, `edited path xN`, `decided #`, `asked #`, `indexed key`, `more: ctx_search(...)`. Dedup per compaction by newest seq. Plus marks compaction boundary for recall. | Routing block + directive + auto-memory injection within 10,000 chars (C:hookcmd.go:392, memory/directive.go). |
| UserPromptSubmit | Records prompt row; matches AskUserQuestion option echo (decision rows); after a compaction injects a `<context_mode_recall>` block (BM25 over journal rows + line units, <= 2,048 B, once per row) (U:dispatch.ts:188-270, compaction/recall.ts). | Captures prompt/intent/role/decision events only; never injects (C:hookcmd.go:292). |
| PreToolUse routing | Policy only. User deny rules (Bash, Read, ctx_execute file/code, ctx_batch), WebFetch deny (except claude.ai hosts), Read over 16,384 B deny, one-file shell dump deny (skipped on claude-code because it runs then replaces), curl/http/build deny only for subagent calls. No hints, no nudges, no Agent edit. (U:policy/decide.ts:62-409) | Bash deny rules, curl/inline-HTTP/build redirect (main session, MCP ready), WebFetch redirect, once-per-session Bash/Grep/Read tips, Read guidance >50,000 B, Agent prompt gets routing block appended, optional Bash read guidance (off by default) (C:routing/route.go). |
| PostToolUse | Replaces any host tool output over 4,096 B with a stub (96 B selection + handle line) for Bash, Read, Grep, WebFetch, Write/Edit, MCP; whole output indexed first (U:dispatch.ts:498-597, constants.ts:33,43,46). | Replaces Bash output 5,121-30,000 B only (head 1 KB + tail 1 KB + up to 20 error lines + pointer), indexed `bash:<tool_use_id>` (C:compact/compact.go, hookcmd.go:244). |
| PostToolUseFailure | Decoded as PostToolUse with isError; journals `toolerr`; additionalContext only (U:adapters/claude-code.ts:245-262). | Captures error events (C:hookcmd.go:287). |
| PreCompact | Not registered for Claude Code (handler exists for Gemini/Copilot/VS Code). Compaction detected at SessionStart(compact). | Registered; calls `CompactSession` (C:hookcmd.go:318). |
| Stop | Not registered. | Registered; records turn_end, prints `{}`. |
| SubagentStop / agent_id | Not registered. `agent_id`/`agent_type` on PreToolUse/PostToolUse drive cases A/B/C (U:policy/subagent.ts, dispatch.ts:354-386, 498-540). | No SubagentStop. `agent_id` only disables redirects and Bash compaction. Agent tool launch/complete events captured. |
| statusline | Dropped. v1 statusLine entry only reported by doctor (U:constants.ts:917,980). | Kept. |

Captured journal kinds. Upstream: `prompt`, `edit`, `cmd`, `toolerr`, `index`, `cost`, `decision` (U:contracts/types.ts:47), plus server-written rows for own ctx_* calls. cmgo: about 30 event types in categories file/git/error/decision/plan/skill/subagent/rule/env/intent/role/goal/cwd/blocker/user-prompt/session (C:internal/capture/*).

---

## 1. Missing in cmgo (upstream has, cmgo does not)

### H1. Replacement of all large host tool output, not just Bash (L, high risk)
- Upstream: PostToolUse replace for every matched tool whose output > REPLACE_TRIGGER_BYTES=4,096 (U:dispatch.ts:498-597, constants.ts:33). Return is REPLACE_RETURN_BYTES=96 B selection of 48 B chunks + handle line `ctx_search({queries:[...], source:"sN"}) (N B); queries:[""] is in order.` (constants.ts:43-62). JSON shapes get a 256 B digest (SHAPE_RETURN_BYTES, constants.ts:45). Output is swapped through the tool's own output schema (U:adapters/claude-code.ts:55-125, 188-198) because Claude Code ignores a mismatching `updatedToolOutput`.
- cmgo: only Bash (C:hookcmd.go:244). Read, Grep, WebFetch, Glob and every MCP tool reach the model whole.
- Why it matters: that is where upstream's measured savings come from (4096 trigger saves 41.99% on its 28,390-call replay, U:constants.ts:28-30).
- Risk: highest of anything in this report. Upstream's own ADR-0027 states 44.02% of full-Read replaces were followed by a whole read (a lost bet), and the owner called the result "a very bad experience" (ADR-0027 section 0, 2.1). With a 96 B return the model sees almost no values. Edit needs exact bytes: a replaced full Read of a 4-16 KB file breaks the Read-then-Edit habit. Upstream's baseline run: v2 arm 2/36 = 5.6% vs direct 72.2% correct after /compact (U:e2e/live/compact-hard/PREREG.md, baseline table), because the model never saw values.
- If ported at all: copy upstream's mitigations (H3, H5, H6) first, and keep Read excluded (see D2).

### H2. Whole-file Read deny over 16,384 B (S, medium risk)
- Upstream: full Read (no offset/limit) of a file > OUTPUT_CAP=16,384 B is denied with one line: "context-mode: N-byte file, over the one-read limit. Run ctx_execute(language, code, file=...)" or, outside the project, "Read in parts with offset and limit, or sed -n '1,200p'" (U:policy/decide.ts:292-324, prompt/hooks/read-deny*.md). Ranged Read never denied. Images/PDF exempt (U:policy/read-media.ts). Own skill/rule files exempt (U:policy/own-file.ts).
- cmgo: no deny. Read of a file > 50,000 B gets context guidance only (C:routing/route.go:78-92). C:readguard.go notes the hints were followed 0/11 times (2026-10-27 audit).
- Why it matters: guidance is ignored (cmgo's own audit), a deny is the only enforced lever on Read. The 2026-10-22 subagent audit found 59% of large-result bytes are 5-16 KB, under every cmgo threshold (C:docs/superpowers/specs/2026-10-22-cmgo-subagent-routing-design.md 1.5).
- Risk: breaks Edit workflows on large files (cmgo's spec rejected deny as O3 for that reason). Subagents with fixed tool lists cannot follow the redirect. Upstream handles this with ranged-read route and own-file exemption.

### H3. Lost-bet memory (M, low risk)
- Upstream: after a ranged Read of a file whose full Read was replaced, the key is marked lost for the session; the next output under OUTPUT_CAP passes whole. Cleared on compaction (U:dispatch.ts:588-600 `betKey`, `rangedAfterBet`, `endLostBets`, ADR-0027 D3).
- cmgo: not applicable today because no Read/other replace exists. Becomes required if H1 is ported. Bash compaction has no equivalent (the model re-runs with `# cmgo:full`, C:compact.go:20).
- Why it matters: caps repeat damage per key to one.

### H4. UserPromptSubmit recall injection after compaction (M, low-medium risk)
- Upstream: after a compaction, each prompt is BM25-ranked against this session's journal rows and stored line units; whole rows with score >= RECALL_MIN_SCORE=5 go out in a `<context_mode_recall>` block of <= 2,048 B, each row once per session (U:dispatch.ts:251-285, compaction/recall.ts, constants.ts:419-437).
- cmgo: nothing on UserPromptSubmit (C:hookcmd.go:292). Only the SessionStart directive at compaction.
- Why it matters: upstream measured "0 of 50 clean T-CMP sessions" ever called a tool for lost state, so push beats pull (U:dispatch.ts:236 comment). Final upstream compact-hard: main 36/36, held-out 18/18, median tokens after compaction about 11.7k vs 45-67k (U:docs/architecture/adr/0009 changelog, round 4; U:bench/evidence/comparison/README.md:29). Caveat: these were measured with H1 in place (output replaced, so values were otherwise hidden). cmgo gives the model full output, so its baseline is the "direct" arm: 72.2% on the same probe (U:PREREG.md). The recall block raises it only where compaction dropped values.
- Risk: injected text per prompt, up to 2 KB; cache-prefix unaffected (appended to the new turn). Misfires inject unrelated rows.

### H5. Persisted-Bash output read and indexed whole (v2.2.x) (S-M, low risk)
- Upstream: when Claude Code spills an over-limit Bash result to `persistedOutputPath` and gives the hook only the head, the hook reads the file (only inside `<claude dir>/projects/<project>/<session>/tool-results/`, plain file, <= 16 MiB, U:dispatch.ts:745-765, constants.ts:731) and indexes the whole text. The replace pointer then adds ` The whole output is also in "<file>"; Read it with offset and limit.` (constants.ts:77-79); the host's persisted fields are dropped from the replaced object (U:adapters/claude-code.ts:188-196). A ranged Read of that file passes whole (U:dispatch.ts:498-505).
- cmgo: skips Bash output > 30,000 B because Claude Code spills it itself (C:compact.go:17). The model sees Claude Code's own ~2 KB preview and path; nothing is indexed or searchable.
- Why it matters: outputs above 30 KB are the largest and the ones the model most often needs to search. cmgo cannot `ctx_search` them.
- Risk: file read inside the hook (latency, path containment must be strict as upstream's D-SEC-PERSIST-1). `persistedOutputPath` field presence in `tool_response` must be confirmed against the live Claude Code build (not verifiable here).

### H6. Handle line after every replace: size + ordered read + persisted file + MCP-free twin (S, none)
- Upstream: pointer names the short source id `sN`, the byte size, `queries:[""]` as in-order read, and (for callers with a shell) ` Or run: node search.mjs <id> <terms> <project-dir>` which works with no MCP server (U:constants.ts:56-79, dispatch.ts:560-575).
- cmgo: pointer is the label string `bash:<id>` and a `# cmgo:full` re-run instruction (C:compact.go:78-79). The pointer assumes the cmgo MCP server is up (checked via `MCPReady` sentinel, C:hookcmd.go:269).
- Why it matters: after /compact the host summary keeps only the pointer. Upstream found that the pointer must survive summary and be callable; the first handle line without a short id caused 0 hits (U:DEVIATIONS D-CR3-HANDLE-1).

### H7. State block "indexed sources" and "open errors" with `ctx_resume` pointers (M, low risk)
- Upstream renders `indexed <key>` per index row and `error #seq tool: key` for unresolved failures; a line over POINTER_MIN=640 B becomes `#seq (N B) ctx_resume(seq:N)`; ends with `more: ctx_search(queries:[...], scope:"session")` listing skipped items' queries (U:compaction/render.ts, candidates.ts:60-110).
- cmgo: directive has no section for Bash-compacted sources. grep for `bash:` in C:internal/memory and C:internal/capture gives no hit. After a compaction the model is not told that `bash:<tool_use_id>` sources exist.
- Why it matters: this is exactly upstream's PREREG diagnosis 1-3 (block lists no tool output, so the model does not know a value exists to fetch). It applies to cmgo's Bash compaction at a smaller scale.

### H8. Subagent protocol cases A/B/C (L, medium risk)
- Upstream: resolves the subagent's tool set (built-in types, project/user/plugin agent files, `--agents` JSON; U:policy/subagent.ts) and picks: A (has ctx tools: deny with redirect), B (shell only: deny rewritten to a `run.mjs` wrapper, U:dispatch.ts:388-401), C (neither: command runs, output replaced with a handle that names only callable tools, U:dispatch.ts:498-540). Subagent PostToolUse of own ctx_* names the subagent on the server's row via call id (U:dispatch.ts:441-448).
- cmgo: `agent_id` only turns off redirects (C:route.go:110) and Bash compaction (C:hookcmd.go:245); Agent prompt gets the routing block appended (C:route.go:195). Spec 2026-10-22 decision O0 (no change) after finding 0 ctx_* calls by subagents.
- Why it matters: subagents hold 73% of large-result bytes (general-purpose). Subagent contexts are separate and 0 of 1,354 ever compacted (C spec 1.6), so benefit is smaller than the byte share.
- Risk: needs a wrapper script/binary (`cmgo-hook run`) and tool-set resolution; deny on a subagent that cannot follow it is the #1311 failure upstream fixed (D-SUB-NOCTX-1).

### H9. Decision rows from AskUserQuestion (S, none)
- Upstream: rule 1 `Q: <question> -> A: <label>` from the tool answer; rule 2: a prompt equal to an offered option label becomes `A: <label> ref: #seq` (U:core/hooks/decision.ts). They appear as `decided #seq:` lines and are indexed under a decision source.
- cmgo: `decision_question` events and `decision` category exist (C:capture/decision.go); the option-echo rule (user types the label as a prompt) not found.
- Needs confirmation by reading C:capture/decision.go; marked partial.

### H10. User-deny enforcement for ctx_* tools in the hook (S, low)
- Upstream: PreToolUse applies Bash/Read deny rules to ctx_execute `file` and `code` and every ctx_batch command (U:decide.ts:130-160). Read(...) rules also checked against Read tool paths.
- cmgo: hook enforces Bash rules only (C:route.go:76-85). ctx_execute_file/ctx_execute path checks live in the MCP server (internal/security, outside this scope). Read(...) rules are enforced by Claude Code itself.
- Likely already covered server-side; listed so the other area owner can confirm.

### H11. Hook-failure fail-safe output table (S, low)
- Upstream: on any internal failure the hook exits 0 with a valid host shape and, for PreToolUse of shell/Read/Grep/fetch, a redirect line instead of silently allowing (D-HNE-GUARD-1, U:core/hooks/fallback.ts, constants.ts:304-330). Sets `HOOK_FAULT_ENV` seams per stage.
- cmgo: hook always exits 0, logs to hook-errors.log, drops events on busy (CLAUDE.md). Silent allow.
- Which is right depends on whether protection matters more than availability; upstream denies a flooding call after failure.

---

## 2. Changed (both have it, behavior differs)

### H12. Replacement size and shape (M, high risk)
- Upstream: trigger 4,096 B, return 96 B. Selection ranked by command/file/pattern/URL + last user prompt (U:dispatch.ts:550-575, constants.ts:43-46).
- cmgo: trigger 5,121 B (5,120 default, threshold exclusive), up to 30,000 B, return up to about 2,300 B (head 1 KB + tail 1 KB + <= 20 lines <= 200 B each + pointer) (C:compact.go:12-20,50-80).
- Why it matters: cmgo is about 24x more generous per replaced output and keeps head and tail where Bash errors usually are. Safer for values, saves less. Upstream's own data shows the 96 B return was reached by sweeps (1024 -> 512 -> 96) while measuring net-bytes, then reversed course (ADR-0027 D4: gate on task cost, not bytes). cmgo's choice is consistent with that.
- Not a recommendation to match upstream.

### H13. Replacement object shape (S, low)
- Upstream returns the host's own object with stdout/stderr swapped and persisted fields dropped (`{interrupted:false, ...host, stdout, stderr:""}`, U:claude-code.ts:188-196); non-Bash shapes via per-tool slots (Read file.content, Grep content, Glob filenames, WebFetch result).
- cmgo writes `{stdout, stderr:"", interrupted, isImage:false}` (C:hookcmd.go:279). Drops `returnCodeInterpretation`, `backgroundTaskId` and other host fields.
- Why it matters: if Claude Code validates against the output schema, extra or missing fields were the cause of "does not match Bash's output shape; using original output" (U:claude-code.ts comment D-M7-SV-1). cmgo's shape is accepted today (live), but a Claude Code update adding a required field would silently disable compaction. Worth a doctor check.

### H14. SessionStart content on startup/resume/clear (M, medium)
- Upstream: ~100 B hint once per session. cmgo: ~6 KB routing block every start, plus directive on resume (up to 10 KB).
- Why it matters: cmgo spends ~1.5-2.5k tokens at every session start and every compaction. The upstream hint depends on a `ctx_resume` tool (not in cmgo). Not directly transferable; the equivalent is shrinking the routing block or moving it to MCP `instructions` (U:instructions.md is 5 lines, ~480 B). Needs a measurement of cache effect (ADR-0021 upstream is about prompt-cache safety; not read).
- `clear` source: cmgo treats it as startup (prints routing block, no event). Upstream also silent besides the hint.

### H15. Post-compaction block: 2,048 B budgeted vs 10,000-char directive (M, medium)
- Upstream: renderState is a budgeted lazy greedy picker (score x section decay / bytes, U:render.ts:56-90) with pinned last request, never cuts a line; pointer lines for long ones.
- cmgo: sections cut to last n items (10, 5, 2, 1) to fit 10,000 UTF-16 units (C:hookcmd.go:392-406). Includes git, env, rules, skills, plan state, subagent tasks, Pending Tasks, Key Decisions, Last Request (cut 300), `<continue_from>` (C:directive.go).
- Why it matters: cmgo carries far more state (plan mode status, subagent tasks, pending tasks) which upstream does not capture. But it is 5x larger. Upstream also resolved errors by structure ("open unless a later row of that key succeeded", U:candidates.ts:78-95); check cmgo's `Unresolved Errors` resolves them the same way (not verified).
- Upstream's "asked/decided" lines are per-prompt (`asked #seq: first line`, `decided #seq: ...`); cmgo has Last Request + Key Decisions, no earlier-requests list.

### H16. Where compaction is detected (S, low)
- Upstream: no PreCompact hook on Claude Code at all (ADR-0009 line 13, 112): SessionStart(compact) computes and marks. cmgo keeps a PreCompact hook that calls CompactSession (C:hookcmd.go:318).
- Why it matters: one fewer process spawn per compaction if cmgo's PreCompact only records; check whether `CompactSession` can move into SessionStart(compact). Low priority.

### H17. WebFetch redirect (S, low)
- Upstream denies WebFetch always except claude.ai, claude.site, claudeusercontent.com (U:constants.ts:352, decide.ts:213-218), regardless of MCP state and subagent status. Names `ctx_index` then `ctx_search`.
- cmgo redirects only when the MCP server is ready and the caller is not a subagent (C:route.go:62-70, `canRedirect`), names `ctx_fetch_and_index`. No host allow-list; claude.ai artifact URLs get denied in cmgo.
- Claude Code fetches claude.ai artifacts through WebFetch only with login; upstream issue #1006/#945. Worth the allow-list (S).

### H18. curl/wget/inline HTTP/build redirects (S, low)
- Upstream limits them to subagents and hosts with no replace (U:decide.ts:232-245): on claude-code the main session runs the command and PostToolUse replaces large results.
- cmgo redirects them in the main session when MCP ready (C:route.go:84-106) and returns `echo "<msg>"` modified command (deny via Format).
- Which side is better depends on false-positive rate: upstream removed the main-session deny because replace handles large output. cmgo has no replace for those, so its redirect stays needed.

### H19. Stop-hook events (S, none)
- Upstream drops Stop entirely for Claude Code (it only existed for Codex; it returns allow before any project work, U:dispatch.ts:119). cmgo writes `turn_end` per Stop. It costs one hook process per turn. Check whether any consumer (stats, memory) reads `turn_end`.

---

## 3. v2 dropped what cmgo has (keep unless data says otherwise)

| ID | cmgo feature | Upstream status | Note |
|---|---|---|---|
| D1 | statusline binary (C:hookcmd/statusline.go, internal/stats) | dropped; only v1 statusLine is detected and reported (U:constants.ts:917,980) | cmgo-only value. Keep. |
| D2 | Bash/Grep/Read once-per-session tips and Read guidance | "No hints" (D-M7-RR-2, U:decide.ts:3, 66) | Upstream measured them as ineffective in its own audit; cmgo's audit agrees (0 of 11 Bash read hints followed, 2026-10-27). cmgo already turned Bash read guidance off by default. Tips on Grep/Read/Bash could be dropped (S), saving per-session bytes. |
| D3 | Agent tool prompt injection of the routing block (C:route.go:195) | not done; PreToolUse does not match Agent | cmgo's own spec found 3.3% of TS-era subagents followed it (spec 1.3). |
| D4 | Rich event capture: file/git/plan/skill/subagent/rule/env/cwd/intent/role/blocker/worktree events (C:capture/*) | upstream journal has 7 kinds and no git/plan/env/rule/skill capture | cmgo's directive depends on them (Plan Mode, Skills Used, Git, Project Rules, Environment). Keep. |
| D5 | Plan-mode state (`plan_approved`/`rejected`) used to stop re-proposing a plan | not in upstream | Keep. |
| D6 | PreCompact `CompactSession` + auto-memory injection (C:memory/autoinject.go, automemory.go) | not in upstream | Keep. |
| D7 | `CMGO_BASH_COMPACT_MIN_BYTES`, `CMGO_BASH_NUDGE_MIN_COMMAND_BYTES`, `CMGO_BASH_READ_MIN_BYTES` | upstream removed `CTX_REPLACE_TRIGGER_BYTES` and all env/flag tuning (ADR-0027 D1; owner rule "no env, no flag") | cmgo is a one-user build; env knobs are fine. |
| D8 | Bash compaction keeps head, tail, error lines; `# cmgo:full` re-run opt-out; skips file-reading commands (`routing.ReadsFiles`) | upstream: no head/tail, 96 B, no opt-out | cmgo's design is gentler; upstream's lost-bet data (0.03% of Bash replaces followed by a whole read) says Bash replaces are low-risk anyway. |
| D9 | `statusline`/stats rows for kept-bytes (`IndexBashOutput` kept counter) | upstream does `returned_bytes` per row (D-STATS-RET-1) | different but equivalent accounting. |

---

## 4. Upstream measurements worth checking (and what they say)

1. `e2e/live/compact-hard` (frozen): one session per (question, run, arm). Turn 1 prints a data file with Bash; the runner deletes the file, sends `/compact`, then asks for an exact value. Score is exact match of the `ANSWER:` line. Only the baseline is in the clone: `e2e/live/compact-hard/results/2026-10-24-baseline-main-sonnet-5-5.json`, summarized in PREREG.md: direct arm 26/36 = 72.2% at $9.14, v2 arm 2/36 = 5.6% at $1.72. Direct recovers values from the host's own persisted output copy then greps it.
2. Later rounds only appear as ADR-0009 changelog lines and `bench/evidence/comparison/README.md:29`: round 2 44.4%, round 3 20.8% / 100%, round 4 main 100% (36/36), held-out 18/18; tokens after compaction median about 11.7k vs 45-67k. The linked `docs/v2/spikes/compact/RESULT.md` is not in the shallow clone, so the raw per-question results for those rounds could not be read.
3. `e2e/live/compact/` (T-CMP): all arms correct 7/10, tool call rate 0/10 after compaction, so the model never pulls (ADR-0009 changelog 2026-10-19 and 2026-10-21). Facts in user prompts survive the host summary, so that probe shows nothing for retrieval.
4. ADR-0027 section 0/2.1 [measured]: in 5,101 local replaces, 0.03% of Bash replaces were followed by a whole read, 44.02% of full-Read replaces were. Corpus from the author's machine, not reproducible from the clone.
5. Bench `bench/replay.mjs` (referenced at U:constants.ts:28-30, not read): 602 files, 28,390 calls, 37.9 MB; 4096 B saves 41.99%, 6144 B 30.89%, 8192 B 23.34%.

Relevance to cmgo: upstream's 100% is measured against a design that replaced everything with 96 B. cmgo's tool output is whole or generously compacted, so the compact-hard baseline for cmgo is the "direct" arm (72.2%), not 5.6%. The only identical failure mode is a Bash output of 5-30 KB compacted into head+tail+error lines then summarized away by the host: values in the middle are lost and the directive does not list the `bash:<id>` source (H7).

---

## 5. What I could not determine

- Whether Claude Code 2.1.x today still sends `persistedOutputPath`/`persistedOutputSize` in `tool_response` for Bash, and the actual inline threshold (cmgo assumes 30,000 B; upstream reads whatever the field says). Needs a live probe.
- The raw results behind the round 2-4 compact-hard numbers (file `docs/v2/spikes/compact/RESULT.md` is outside the shallow clone).
- Whether cmgo's `Unresolved Errors` section resolves an error when a later identical command succeeds (upstream does by key). Not read in C:memory/group.go.
- Whether cmgo's decision capture includes the option-label echo rule (H9). Not confirmed from C:capture/decision.go.
- Cache impact of the ~6 KB routing block per start/compact on cmgo vs upstream's 100 B hint. Upstream ADR-0021 (prompt-cache safety) not read.
- The v2.2.2 changelog entry itself: only the code and constants for the persisted-Bash pointer were read; no release notes exist in the clone.
- Hook latency of upstream (node) vs cmgo-hook was not compared; not relevant to behavior gaps.

## 6. Counts

Missing in cmgo: 11 (H1-H11). Changed: 8 (H12-H19). v2 dropped what cmgo has: 9 (D1-D9).
