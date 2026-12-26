# cmgo: upstream v2.2.25 fixes

Source: upstream mksglu/context-mode `v2.2.20..afcc2c78` (v2.2.25 plus 2 commits). Facts and repros: `docs/superpowers/research/2026-12-26-upstream-v2.2.25/delta-{policy,store,exec}.md`; the IDs below (P, S, E) are theirs. Owner decisions, 2026-12-26: port the items with a real effect on this machine, in three PRs; a session purge also deletes what the session indexed; `<hc>` envelopes are not user prompts.

Each item starts with a failing test at an existing seam, then the smallest fix.

## 1. PR 1: session memory and command results

Seams: `capture.UserPrompt`, `Store.PurgeSession`, the `ctx_execute` and `ctx_batch` replies, `Executor.Run`.

- **E1 host envelopes.** `UserPrompt` returns nil when the trimmed prompt is one whole envelope: it starts with `<tag` followed by `>` or whitespace and closes with the first `</tag>`; several in a row count too, text around or between them does not. Tags: upstream's Claude Code list (`task-notification`, `agent-message`, `cross-session-message`, `system-reminder`, `system-note`, `relay`, `wake`) plus `teammate-message` and `hc`. The four TS prefixes stay as they are. A prompt that only quotes or starts with such a tag stays a prompt, and `<pasted_content>` is not in the list: the user pasted it. Rows already stored are not touched. Unlike upstream, the envelope is not indexed as a source.
- **E5/S1 purge.** `PurgeSession` also deletes the project's sources with that `session_id`, with their chunks. Rows counted: events, meta, chunks and sources, as `PurgeSource` counts. The ctx-purge skill text says so.
- **E3 signal death.** `executor.Result` carries the signal name when a signal cmgo did not send ended the process (not on timeout, output cap or cancel). `ctx_execute` answers `Killed by signal <SIG>.` as the first line with `isError`, then the output; upstream drops the output, cmgo keeps it. In `ctx_batch` a signal death stops the batch with that line, as upstream; the output before it is kept in the block.
- **E2 batch exits.** Before the sections: `exit <c> (command <n>)` for each earlier non-zero exit, `exit <c>` for the last, then `Not run: command <n>.` or `Not run: commands <a> to <b>.` for commands a stop left unrun. These lines count in the reply budget.
- **E4 background timeout.** With `background: true`, a `timeoutMs` the caller gave kills the process group at that bound. Without one there is no bound, as today. Children left behind by a leader that has already exited are not killed, as upstream: their group id may be reused by then.
- **E8 wording.** The `ctx_execute` description says `Runs code on the host as the user, in the project directory`; the tool title drops "in a sandbox". README likewise.

## 2. PR 2: permission rules

Seams: `security.Policy` checks, `security.AskCommand`/`AskCode`, the tool replies.

- **P1.** A session in a linked worktree or a repo subdirectory also applies `<main checkout root>/.claude/settings.local.json` (not `settings.json`, which Claude Code reads from the start directory only). Skipped when that root is the home directory. No git process.
- **P2.** An un-anchored `Read(...)` deny is matched from every root the call may read (worktree, other worktrees, scratchpad, host roots), not only the project directory: a file is matched by its path from the innermost root that holds it, so a rule on a folder above a nested worktree does not reach into it.
- **P4.** A bare `Bash` or `Read` deny rule, and a bare `Bash` ask rule, means match-all. A bare allow rule is not read: a match-all `Read` allow would open every path to the tools. Bare `Bash` deny blocks shell `ctx_execute`, `ctx_batch` and commands embedded in other languages, as `Bash(*)` does; it does not block other code.
- **P7.** `ctx_search` (ranked, in order, timeline) leaves out sources whose label, resolved in the source's worktree, a Read deny rule covers now, and refuses a `source` that names one. With no Read deny rule there is no extra work. A source gets the answer `ctx_index` would give for its file now; one outside every current root is matched from its own directory. Limits: a file indexed under a custom label cannot be traced; a label stored in two worktrees is refused when its newest copy is denied.
- **P9.** An anchored rule (`//`, `~/`, `/`) written through a symlinked directory also matches the real path.
- **P10, cheap part.** `exec`, `eval`, `$'...'` words, `ksh -c`. Not: stdin-fed shells, variables, `find -exec`, `git -c`.
- **P11.** Argv lists in JavaScript, Ruby and Go are joined as the Python branch does.

`internal/hookcmd` links this package: no new heavy import, and `bench/hook-latency.py` runs before and after on the same machine.

## 3. PR 3: search and fetch

Seams: `ctx_search` replies / `Store.SearchWithFallback` + `(*Store).Snippet`, `store.ChunkSpans`/`ChunkPlainText` through `Index`, `Fetcher.Fetch`.

- **S3.** When a query term has no literal position in the chunk, the snippet window is placed on the words the store tokenizer matches (porter stem, accents removed), so `loi ket noi` shows the `LỖI kết nối` line. Terms with a literal position give the same snippet as now. A body over 64 KB keeps the old placement, because the in-memory table's pages are never given back.
- **S2.** A token cut by the chunk limit is put whole (at most 128 characters each side of the cut) in the title of the chunk before the cut, so it is found. Chunk contents do not change, and no reply shows the added title.
- **S4.** A fetched body is decoded by its declared charset: the header, else the HTML meta in the first 1,024 bytes. None declared, an unknown one, or one of the WHATWG "replacement" labels: UTF-8, as today.
- **S6.** A response that still carries a non-identity `Content-Encoding` after Go's own gzip handling is an error, not indexed bytes.

## 4. Not done

P3, P5, P6, P8, the rest of P10, S5, S7, S8, E9a, E10: no rule or data on this machine needs them today. E6: cmgo stops commands at stdin EOF on purpose. The research notes keep their repros.

## 5. Checks per PR

`go build ./...`, `go vet ./...`, `gofmt -l .` empty, `go test ./... -count=1`, `go test -race ./... -count=1`. Goldens change only with a row in the known-diffs file.
