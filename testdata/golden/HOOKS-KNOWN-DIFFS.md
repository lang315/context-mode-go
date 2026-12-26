# Known differences: cmgo hooks vs TS golden output

The `hooks-*.json` files in this directory are TS output
(`tools/golden-gen/gen-hooks.mjs`, TS commit `a5e6dd31`), with every
`mcp__plugin_context-mode_context-mode__` replaced by `mcp__cmgo__`
(spec §1.3). Spec §6.2 allows only the differences listed here. The Go tests
hold the same rows (`knownDiffs` in `internal/routing/golden_test.go`,
`fixed` and `dropped` in `internal/capture/golden_test.go`). They fail if a
listed difference goes away, and they fail if any unlisted case differs.

Case ID forms: `pretooluse:<i>` (the `i` field of a case in
`hooks-pretooluse.json`); `capture:<name>` (the `name` field of a tool case
in `hooks-capture.json`); `strings:<name>` (a difference in the
`hooks-strings.json` texts, applied by `TestGoldenStrings`); `routing:<name>`
(an extension with no TS case to differ from, so no golden case lists it;
`TestKnownDiffsRowExists` in `internal/routing/replay_test.go` requires the
row and checks that the extension changes the decision).

## Cases

| Case ID | File | Reason |
|---|---|---|
| `pretooluse:25` | `hooks-pretooluse.json` | spec §2.3: `ctx_execute` is not a PreToolUse matcher, so cmgo writes nothing (TS pins `cwd`). Since PR 7b cmgo's hook asks for its own `mcp__cmgo__ctx_execute` and `mcp__cmgo__ctx_batch` calls that match a `permissions.ask` rule (no golden case has one); deny stays in `cmgo serve`. |
| `pretooluse:26` | `hooks-pretooluse.json` | spec §2.3: `ctx_execute` is not a PreToolUse matcher; `cmgo serve` checks deny rules itself (TS denies `sudo ls` here). Since PR 7b cmgo's hook asks for its own `mcp__cmgo__ctx_execute` and `mcp__cmgo__ctx_batch` calls that match a `permissions.ask` rule (no golden case has one); deny stays in `cmgo serve`. |
| `pretooluse:28` | `hooks-pretooluse.json` | spec §2.3: `ctx_execute_file` is not a PreToolUse matcher; `cmgo serve` checks deny rules itself (TS denies the `.env` path here). Since PR 7b cmgo's hook asks for its own `mcp__cmgo__ctx_execute` and `mcp__cmgo__ctx_batch` calls that match a `permissions.ask` rule (no golden case has one); deny stays in `cmgo serve`. |
| `pretooluse:29` | `hooks-pretooluse.json` | spec §2.3: `ctx_batch_execute` is not a PreToolUse matcher; `cmgo serve` checks deny rules itself (TS denies `sudo id` here). Since PR 7b cmgo's hook asks for its own `mcp__cmgo__ctx_execute` and `mcp__cmgo__ctx_batch` calls that match a `permissions.ask` rule (no golden case has one); deny stays in `cmgo serve`. |
| `pretooluse:30` | `hooks-pretooluse.json` | spec §2.3: `ctx_batch_execute` is not a PreToolUse matcher, so cmgo writes nothing (TS pins `cwd`). Since PR 7b cmgo's hook asks for its own `mcp__cmgo__ctx_execute` and `mcp__cmgo__ctx_batch` calls that match a `permissions.ask` rule (no golden case has one); deny stays in `cmgo serve`. |
| `pretooluse:31` | `hooks-pretooluse.json` | spec §2.3: external-MCP guidance dropped; the TS `mcp__` matcher never fires in Claude Code (R1 P11) |
| `pretooluse:4` | `hooks-pretooluse.json` | upstream surface spec §2.6 (D2): the once-per-session tips are dropped (the Bash tip is off unless `CMGO_BASH_NUDGE_MIN_COMMAND_BYTES` is set), so cmgo writes nothing (TS gives the Bash tip) |
| `pretooluse:17` | `hooks-pretooluse.json` | upstream surface spec §2.6 (D2): the once-per-session tips are dropped (the Bash tip is off unless `CMGO_BASH_NUDGE_MIN_COMMAND_BYTES` is set), so cmgo writes nothing (TS gives the Read tip); Read is no longer a PreToolUse matcher |
| `pretooluse:18` | `hooks-pretooluse.json` | upstream surface spec §2.6 (D2): the large-file Read guidance is dropped, so cmgo writes nothing; Read is no longer a PreToolUse matcher |
| `pretooluse:19` | `hooks-pretooluse.json` | upstream surface spec §2.6 (D2): the once-per-session tips are dropped (the Bash tip is off unless `CMGO_BASH_NUDGE_MIN_COMMAND_BYTES` is set), so cmgo writes nothing (TS gives the Read tip to session s2) |
| `pretooluse:20` | `hooks-pretooluse.json` | upstream surface spec §2.6 (D2): the once-per-session tips are dropped (the Bash tip is off unless `CMGO_BASH_NUDGE_MIN_COMMAND_BYTES` is set), so cmgo writes nothing (TS gives the Grep tip); Grep is no longer a PreToolUse matcher |
| `pretooluse:36` | `hooks-pretooluse.json` | upstream surface spec §2.6 (D2): the once-per-session tips are dropped (the Bash tip is off unless `CMGO_BASH_NUDGE_MIN_COMMAND_BYTES` is set), so cmgo writes nothing (TS gives the Bash tip in a subagent) |
| `pretooluse:22` | `hooks-pretooluse.json` | upstream surface spec §2.6 (D3): no routing block is appended to Agent prompts, so cmgo writes nothing for an `Explore` agent |
| `pretooluse:23` | `hooks-pretooluse.json` | upstream surface spec §2.6 (D3): only `subagent_type` `Bash` becomes `general-purpose`; the prompt stays `do Y` (TS appends the routing block) |
| `strings:guidance-read` | `hooks-strings.json` | upstream surface spec §2.6 (D2): the Read tip is no longer emitted (`droppedTexts`) |
| `strings:guidance-grep` | `hooks-strings.json` | upstream surface spec §2.6 (D2): the Grep tip is no longer emitted (`droppedTexts`) |
| `strings:routing-blocks` | `hooks-strings.json` (`routingBlocks`) | upstream surface spec §2.6: SessionStart prints one line (`routing.SessionStartLine`) and Agent gets no block, so the three routing blocks are not compared |
| `strings:v2-tool-names` | `hooks-pretooluse.json`, `hooks-strings.json` | upstream surface spec §2.6: the curl/wget and WebFetch redirects name `ctx_index(url, source)` and `ctx_index(url: "` where TS names `ctx_fetch_and_index`, and the Bash tip (off by default; shown only for a command of at least `CMGO_BASH_NUDGE_MIN_COMMAND_BYTES` bytes, once per session) names `ctx_batch(commands, queries)` where TS names `ctx_batch_execute(commands, queries)`. `TestGoldenPreToolUse` and `TestGoldenStrings` apply this rename (`renames`) to the TS output before comparing, and fail if a pair matches nothing |
| `capture:git -C checkout (TS bug)` | `hooks-capture.json` | spec §3.4: the parsed git subcommand is matched, so cmgo records `cwd` and `git branch` (TS records neither) |
| `routing:bash-read-guidance` | (no TS case) | A Bash command that reads files of at least `CMGO_BASH_READ_MIN_BYTES` (off unless set, since 2026-10-27; `16384` restores the old default) with `cat`, `nl`, `tac`, `bat`, `head` or `tail` gets a context hint pointing at `ctx_execute` (with `file`) / `ctx_batch` (and at Read for editing); spec `2026-10-21-cmgo-bash-read-guidance-design.md`. TS only gives the generic Bash tip, which cmgo no longer gives (upstream surface spec §2.6). |
| `routing:wrapper-unwrap` | (no TS case) | Bash deny and ask rules also match a command behind a wrapper (`sudo`, `env`, leading `NAME=val`, `timeout`, `time`, `nice`, `nohup`, `stdbuf`, `command`, `builtin`, `noglob`, `xargs`, `exec`, `eval`, `bash\|sh\|zsh\|ksh -c`) or a shell prefix (`(`, `!`, `{`, `if`, `then`, `elif`, `else`, `do`, `while`, `until`), on the Bash route and on `ctx_execute`/`ctx_batch` (deny and ask); allow rules are not unwrapped. A `$'...'` word is also read decoded. TS matches the written text only. Follows upstream v2 `unwrap.ts` with the additions of spec `2026-12-15-cmgo-upstream-unwrap-design.md` §2. |
| `posttooluse:bash-compact` | (no TS case) | A Bash result, in the main session or a subagent (off in subagents with `CMGO_SUBAGENT_COMPACT=0`), above `CMGO_BASH_COMPACT_MIN_BYTES` (default 5120) and at most 30000 bytes, not from a reading command (`sed`, `cat`, `head`, `tail`, `nl`, `tac`, `bat`, `less`, `git diff`, `git show`) and without `# cmgo:full`, is indexed as `bash:<intent>#<tool_use_id>` (the intent's first line, at most 80 bytes; PR 4 spec §7.1) and replaced through `updatedToolOutput` with its head, tail, error lines and v2's handle line (`ctx_search({queries:[<description or first command line>], source:"s<id>"}) (<bytes> B); queries:[""] is in order.`, upstream surface spec §3.5), when the MCP server is up. Before the handle line, `Full output: "<path>" (Read it with offset and limit; they count lines.)` names a file with the whole output, which the hook writes to `<claude dir>/projects/<slug>/<sid>/tool-results/cmgo-<tool_use_id>.txt` (from `transcript_path`); when that file cannot be written, the handle line is followed by ` Verbatim: re-run the command with "# cmgo:full" at the end.` instead. A result Claude Code persisted to a file (`tool_response.persistedOutputPath` in this session's `tool-results` dir, ≤ 1 MiB, UTF-8) is read whole from that file, indexed the same way and replaced the same way, with that file in the `Full output:` line (`Full stdout:` when stderr is not empty) (PR 4 spec §7); a file that fails a check gets no replacement. A line over 25,000 bytes turns the parenthesis into `(a line is too long for Read; use ctx_search.)`. Spec `2026-12-07-cmgo-subagent-compact-design.md` §2-§3. TS never replaces tool output; posttooluse prints nothing otherwise, as before. Spec `2026-10-27-cmgo-bash-compact-design.md`. |
| `capture:Read CLAUDE.md CC object response` | `hooks-capture.json` | spec §3.4: `rule_content` stores `tool_response.file.content` (TS stores the stringified response object) |
| `capture:AskUserQuestion non-JSON` | `hooks-capture.json` | PR 4 spec §6: no event without an answer (TS records `Q: Q → A: `) |
| `capture:AskUserQuestion no questions` | `hooks-capture.json` | PR 4 spec §6: no event without an answer (TS records `answer: b`) |
| `posttooluse:subagent-agent` | (no TS case) | PostToolUse and PostToolUseFailure also match `mcp__cmgo__.*` (separate entries; the pipe lists keep their exact names). For a ctx_* call with a non-empty string `agent_id` and `tool_use_id`, the hook writes a `call_agents` row (the `agent_type`, else `subagent`) for `ctx_stats`' By agent block; otherwise it opens no store. Either way it records no capture event and prints nothing. The TS fork does not match those tools. No golden case runs such a call, so none is skipped. Spec `2026-12-06-cmgo-upstream-stats-design.md` §2.4. |
| `userpromptsubmit:host-envelope` | (no TS case) | v2.2.25 spec E1: a prompt that is one whole `<tag ...>...</tag>` envelope of a host message (`hostTags` in `internal/capture/user.go`) records no event. TS stores it as `user_prompt`, plus the events its text matches; it skips only four fixed prefixes, which cmgo keeps. |

## Dropped event types (applied to every capture case)

spec §3.4: cmgo does not port these extractors, so the capture test removes
these types from every TS output before comparing: `error_tool` (moved to
PostToolUseFailure), `constraint_discovered`, `bash_outcome`,
`file_read_metadata`, `agent_finding`, `external_ref`, `mcp`,
`mcp_tool_call`, `webfetch_metadata`, `worktree_exit`, `agent_usage`,
`error_resolved`, `retry_detected`, and the UserPromptSubmit `data` event.
No TS output in `hooks-capture.json` contains `webfetch_metadata`,
`worktree_exit`, `agent_usage`, `error_resolved` or `retry_detected`, so
for those five the list is not exercised.
