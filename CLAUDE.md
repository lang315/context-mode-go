# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`cmgo` is a Go rewrite of the TypeScript `context-mode` Claude Code plugin, for one user, on Claude Code only, on macOS. The main goals are low memory, low disk writes and fast hook start-up. The tool surface (`ctx_execute`, `ctx_batch`, `ctx_search`, `ctx_index`, `ctx_resume`, `ctx_purge`: names, parameters, descriptions, reply formats, ranking, snippets and reply shaping) follows upstream context-mode v2.2.7, plus three v2.2.20 fixes (spec `2026-12-15-cmgo-upstream-v2220-surface-design.md`): the short scratchpad path, a handle `source` that names one source, and no https to http redirect. The v2.2.25 fixes in spec `2026-12-26-cmgo-upstream-v2225-design.md` are ported too. Everything else (hooks, thresholds, stats, other text) matches the TS fork at `/Users/lang/GolandProjects/github.com/lang315/context-mode`, commit `a5e6dd31`, byte for byte, except the `routing:` extensions listed in `testdata/golden/HOOKS-KNOWN-DIFFS.md`.

The design record is in `docs/superpowers/specs/` (one spec per sub-project: core, hooks, session memory, stats, doctor/import) and `docs/superpowers/plans/`. Code comments cite these as `spec §N` and cite TS code as `S:` (`src/server.ts`), `E:` (`src/executor.ts`), `ST:` (`src/store.ts`) and upstream mksglu/context-mode source as `U:` (a path under `src/core/`, at the version the citing spec names) with line numbers. Read the matching spec section before changing behavior.

## Commands

```sh
go build ./...
go test ./... -count=1                         # about 20 s, all 23 packages
go test -race ./... -count=1
go test ./internal/store -run TestGolden -count=1   # one package / one test
go vet ./...
gofmt -l .                                     # must print nothing

# Binaries (bin/ is gitignored)
go build -o bin/ ./cmd/cmgo ./cmd/cmgo-hook
go install ./cmd/...                           # replaces the binaries the live ~/.claude uses

# Acceptance benches (macOS only, use proc_pid_rusage)
python3 -I bench/footprint.py bin/cmgo         # 8 serve processes, phys_footprint <= 100 MB
python3 -I bench/idle-writes.py bin/cmgo [seconds]
python3 -I bench/no-node.py bin/cmgo
python3 -I bench/hook-latency.py bin/cmgo-hook [runs]   # p95 <= 10 ms; noisy when load average is high
```

Golden files in `testdata/golden/` are TS output. Regenerate them by hand only, never from `go test`:

```sh
TS_REPO=/Users/lang/GolandProjects/github.com/lang315/context-mode node tools/golden-gen/gen.mjs   # also gen-hooks.mjs
```

## Architecture

Two binaries share one SQLite file, `$CMGO_DIR/cmgo.db` (`CMGO_DIR` defaults to `~/.claude/cmgo`):

- **`cmgo`** (`cmd/cmgo`): subcommands `serve` (MCP server over stdio, one process per Claude session), `install`/`uninstall` (edits `settings.json` hooks and the user MCP entry in `~/.claude.json`), `doctor` (a hook matcher older than the binary's is a WARN), `upgrade`, `import` (one-time import of TS data), `version`, and `hook <event>` for manual runs.
- **`cmgo-hook`** (`cmd/cmgo-hook`): what `install` registers for every hook. It links only `internal/hookcmd` and its deps, never `mcpserver`, `executor` or `fetch`, so each hook fire starts fast. Keep it that way: do not import those packages from anything `hookcmd` reaches.

Data flow:

- **MCP tools** (`internal/mcpserver`): `ctx_execute` (with `file`), `ctx_batch`, `ctx_search`, `ctx_index`, `ctx_resume`, plus `ctx_stats`, `ctx_doctor`, `ctx_upgrade`, `ctx_purge`. `ctx_resume` returns this session's state block on demand, or one event in full by `seq`. `ctx_index` takes `path` (a file or a folder, walked with nested `.gitignore` files), `content` or `url`. `ctx_index` `path` and `ctx_execute` `file` accept the worktree, the repo's other worktrees, the session scratchpad (`<tmp>/claude-<uid>/<slug>/<session id>/scratchpad`, else Claude Code's short `<tmp>/claude-<uid>/s/<12 digits>/scratchpad`) and the host's roots (asked through an input-request round trip only for a path outside the others). `ctx_search` searches the current worktree by default; `scope: "project"` widens it to every worktree and `scope: "session"` narrows it to this session. A `source` given as a handle that no stored label equals acts on that one source in `ctx_search` (ranked and timeline) and `ctx_purge`; a label acts on every source with it. `ctx_purge` with `session` deletes that session's events and the sources it indexed. `ctx_index` `url` refuses a redirect from https to http. Sources have handles `s<base36 id>`. Large output is chunked and indexed into FTS5 (`internal/store`) instead of returned; `ctx_execute` and `ctx_batch` output uses 1024 B chunks (`store.OutputChunkBytes`) so a preview or a batch section can show whole chunks, and `joinSpans` glues a line cut across chunks back together. `internal/executor` runs code in process groups with an output cap. `internal/fetch` guards SSRF at dial time and converts HTML to Markdown. `internal/security` applies the `Bash(...)`/`Read(...)` deny rules from Claude settings files; `Bash(...)` deny and ask rules also match the command behind wrappers (`sudo`, `env`, `timeout`, `nohup`, `xargs`, `exec`, `eval`, `bash -c '…'`, a leading `NAME=val` or `(`/`!`/`if` and others; `internal/security/unwrap.go`), allow rules do not. A bare `Bash` or `Read` deny (or `Bash` ask) matches every call. An un-anchored `Read(...)` deny is matched from the innermost root that holds the file, whichever root that is. In a worktree or subdirectory session the main checkout's `.claude/settings.local.json` applies too (not its `settings.json`). `ctx_search` and `ctx_batch` leave out stored sources whose file a Read deny rule covers now (`internal/mcpserver/readdeny.go`).
- **Hooks** (`internal/hookcmd`, `hookHandlers` map): `pretooluse` routes or blocks tools (`internal/routing`, `internal/security`), and asks before a `ctx_execute` (shell code, or commands embedded in other code) or `ctx_batch` command that matches a `Bash(...)` `permissions.ask` rule (`cmgo: this call matches your ask rule <rule>`; deny stays in `serve`; allow rules are not read). For ctx_* calls the ask lookup and `serve`'s deny check retry line by line when the shell splitter finds no match (`internal/security/lines.go`); the Bash route does not. `posttooluse` compacts a large Bash result, in the main session or a subagent (`agent_id` a non-empty string; `CMGO_SUBAGENT_COMPACT=0` turns subagents off), or reads whole one that Claude Code persisted to a file (at most 1 MiB, in this session's `tool-results` dir) (`internal/compact`, indexed as `bash:<intent>#<tool_use_id>`). Its pointer names a file with the whole output: Claude Code's, or `<claude dir>/projects/<slug>/<sid>/tool-results/cmgo-<tool_use_id>.txt`, which the hook writes (0600, through an `os.Root`, no links) after the store opens and removes when the index write fails (`internal/hookcmd/fullfile.go`); with no usable `transcript_path` it prints the old `Verbatim: re-run` pointer. `serve` removes such files older than 48 h at start; it, `posttoolusefailure`, `userpromptsubmit` and `stop` capture session events into `session_events` (`internal/capture`). Both post events also have a separate `mcp__cmgo__.*` matcher entry: for a ctx_* call made in a subagent (`agent_id` and `tool_use_id` are non-empty strings) the hook writes the agent type to `call_agents` (`internal/hookcmd/callagent.go`); for these tools it captures nothing, and for a main-session call it opens no store. `userpromptsubmit` records nothing for a prompt that is one whole host envelope (`<cross-session-message ...>...</cross-session-message>`, `<agent-message>`, `<hc>` and others, `hostTags` in `internal/capture/user.go`). `precompact` records a compaction in the store (`CompactSession`). `sessionstart` with source `compact` prints the SessionStart line and the v2 state block (`internal/state`, at most 2,048 B) built from the session's events and sources; with source `resume` it prints the line only. `statusline` prints the status line (`internal/stats`). A hook always exits 0. Errors go to `$CMGO_DIR/hook-errors.log`, which moves to `hook-errors.log.1` (replacing an older one) once it is over 1 MiB. On a DB busy timeout the hook drops its events instead of blocking Claude Code.
- **Store** (`internal/store`): ncruces `go-sqlite3` (no cgo) with FTS5. Tables: `sources` (with `worktree` and `first_chunk`), `source_text` (each source's raw text, for the in-order read), `chunks` + `chunks_trigram` (FTS5), `chunks_vocab` (fts5vocab over `chunks`, read by typo correction; `vocabulary` is empty and kept only for older binaries), `session_meta`, `session_events`, `tool_stats`, `stats_totals`, `tool_calls` (one row per ctx_* call that carried Claude Code's `_meta["claudecode/toolUseId"]`) and `call_agents` (the subagent type the hook saw for that id). `ctx_stats` joins the two for its "By agent" block; both are kept 7 days. Schema changes are appended to the `migrations` slice in `store.go`; each entry moves `user_version` up by one. Never edit an existing entry. Migration 11 adds `sources.agent_type` (the subagent type of a subagent's Bash compaction, else ''); the state block lists `agent_type = ''` sources only. Migration 10 gives `chunks` v2's tokenizer (`ftsTokenize`, `porter unicode61 remove_diacritics 2`, so a query without accents matches Vietnamese text) and adds `chunks_vocab`. Ranking (`internal/store/ranking.go`) is v2's `ftsQuery`: porter and trigram lists with no LIMIT (ids and scores only), fusion and tier sort in Go, bodies for the page only, typo correction when the porter list is empty; snippets are v2's `buildSnippet` (`snippet.go`); lean hits, `Same as above:` and the small-source cap live in `internal/mcpserver/search.go`. Since migration 9 a source's chunks are the contiguous rowids `first_chunk .. first_chunk + chunk_count - 1`, and a chunk has the same rowid and `source_id` in `chunks` and `chunks_trigram`; `first_chunk` is NULL when unknown (a row an older binary wrote, a non-contiguous source, no chunks). `insertSource` is the only chunk writer, every chunk delete goes through `deleteSourceChunks` (rowid range plus a `source_id` test; a scan only for NULL), readers use `chunkFilter` or the same range plus the `source_id` test (`Timeline`, `withOrd`), and `serve` fills NULL `first_chunk` at start. The daily cleanup also runs FTS `optimize` (FTS5 deletes leave dead index data until then), and `cmgo install` runs one `VACUUM` when a quarter of the file is free.
- **Config** (`internal/config`): project dir is `CMGO_PROJECT_DIR`, then `CLAUDE_PROJECT_DIR`, then cwd, normalized to absolute and lowercased (as the TS hash input is). `ProjectKey` comes from that dir's git common dir (`config.Resolve`, reads files only, never runs git), so every worktree of a repo shares one key; outside a repo it is the dir itself. `Worktree` is the dir holding `.git` (else the project dir); `sources` rows carry it. `cmgo install` remaps keys that older versions wrote, after a backup. `CLAUDE_CONFIG_DIR` overrides `~/.claude`. Functions take injected `getenv`/`getwd`/`Now` so tests never touch the real home. Other switches: `CMGO_FETCH_STRICT=1` (fetch blocks private IP ranges), `CMGO_BASH_NUDGE_MIN_COMMAND_BYTES` (routing nudge threshold, 1-100000, else off), `CMGO_BASH_READ_MIN_BYTES` (Bash read guidance threshold, 1-100000000; unset or anything else = off, `16384` = the old default), `CMGO_BASH_COMPACT_MIN_BYTES` (posttooluse Bash compaction threshold, 1-30000, default 5120, `0` = off), `CMGO_SUBAGENT_COMPACT` (`0` = no Bash compaction in subagents; anything else = on), `CMGO_PY_COUNTERS` (Python read counters in `ctx_execute`, `0` = off), `CMGO_SOURCE` (source checkout for `upgrade`), `CONTEXT_MODE_DIR` (TS data dir for `import`).

Hook stdin JSON is parsed with `internal/hookio`, which keeps key order and JS string semantics (`JSLen`, `QuoteString`) so the output matches TS exactly. Do not switch it to `encoding/json` maps.

## Parity tests

Golden tests (`golden_test.go` in `store`, `mcpserver`, `fetch`, `routing`, `capture`) compare Go output with the TS goldens. The only allowed differences are listed with IDs in `testdata/golden/KNOWN-DIFFS.md` and `HOOKS-KNOWN-DIFFS.md`. A test fails if a listed difference goes away, so update the list in the same change that fixes or adds a difference.

`mcpserver` `TestGoldenV2Ranking` inserts the chunks v2.2.7 stored for each case of `testdata/golden/v2-ranking.json` and compares the `ctx_search` reply; `store` unit tests read `v2-units.json` (terms, snippets, typo correction). Regenerate both by hand like the others: `node tools/golden-gen/gen-v2.mjs <scratch v2 copy> testdata/golden/v2-ranking.json ranking` (and `v2-units.json units`). Allowed differences are the `ranking:` and `snippet:` rows of `V2-KNOWN-DIFFS.md`.

`mcpserver` `TestGoldenV2` compares the v2 tool handlers with `testdata/golden/v2-tools.json` (v2.2.7 output); allowed differences are in `V2-KNOWN-DIFFS.md`. Regenerate it by hand in a scratch copy of the v2 clone, with `HOME`, `CLAUDE_CONFIG_DIR`, `CONTEXT_MODE_DATA_DIR` and `CLAUDE_PROJECT_DIR` in scratch:

```sh
node tools/golden-gen/gen-v2.mjs <scratch v2 copy> testdata/golden/v2-tools.json
```

`state` `TestGoldenV2State` compares the state block renderer with `testdata/golden/v2-state.json` (v2.2.7 `renderState` output on journal rows), generated the same way with `node tools/golden-gen/gen-v2.mjs <scratch v2 copy> testdata/golden/v2-state.json state`. Its allowed differences are the `state:` rows of `V2-KNOWN-DIFFS.md`.

## Rules for this repo

- cmgo is installed live on this machine: `~/go/bin/cmgo` and `cmgo-hook` serve the real `~/.claude`. When you run a binary by hand, point `CMGO_DIR`, `HOME` and `CLAUDE_CONFIG_DIR` at a scratch dir. Run `cmgo install`, `cmgo import` or `go install` only when the owner asks.
- The TS repo is reference only. Never run `npm install`, `scripts/postinstall.mjs` or `start.mjs` there: they write the real `~/.claude`.
- Upstream mksglu/context-mode is cloned at `upstream/context-mode` (gitignored), the one reference for the v2 surface. Read it with git and read tools only (`git log`, `git show <tag>:<path>`); never run npm, node or any of its scripts there. To generate goldens, copy it to a scratch dir and check out the tag you need there.
- In a shell command that also runs `pkill`/`pgrep`, build the process marker at runtime. A literal marker matches the shell itself.
- `python3 -I` still writes `bench/__pycache__`. It is excluded in `.git/info/exclude`; never commit it.
- Import grouping: stdlib first, then a blank line, then module imports (`github.com/lang315/context-mode-go/...` with third-party).
- Commits and PRs are in English. Every PR body carries evidence: `go vet`, the `go test` result, the `-race` tail, and bench output when performance-relevant code changed.
