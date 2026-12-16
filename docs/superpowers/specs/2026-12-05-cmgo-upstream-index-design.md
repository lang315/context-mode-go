# cmgo upstream sync PR 3: ctx_index path and content, host roots: design

Date: 2026-12-05. Status: decisions approved by the owner (Q44-Q52, §10). This spec covers PR 3 of the upstream v2 sync: `ctx_index` gains `path` (file or folder) and `content` (T1, T2), and the path checks of `ctx_index` and `ctx_execute` accept the folders the host granted the session (C14). It is stacked on PR 2b (#23).

## 0. Context

PR 2a (#22) gave `ctx_index` its v2 name with `url` only. PR 2b (#23) added handles, `source_text`, the ordered read and `config.Resolve` (`Key`, `Worktree`). This PR fills in the rest of `ctx_index` and widens the path boundary.

Inputs: gap reports `docs/superpowers/research/2026-12-04-upstream-v2/gap-tools.md` (T1, T2, T21) and `gap-core.md` (C14). Upstream code read for this spec: `U:tools/index.ts`, `U:index/walk.ts`, `U:project/contain.ts`, `U:project/resolve.ts:153-160`, `src/entries/server.ts:121-240, 320-380`.

Refs: `U:` is upstream v2.2.7 `src/core/` (`593777a`). `G:` is cmgo. The parity rule of the PR 2 spec (§0) holds: v2 is the reference for what this PR ports, ranking and chunking stay cmgo's until PR 6, and replies chosen by ranking or chunking are not compared with v2.

Facts checked for this spec:
- Claude Code 2.1.337, the installed version, declares the client capability `roots: {listChanged: true}` and negotiates protocol `2026-07-28`. A spike in a real session (`research/2026-12-04-upstream-v2/pr3-roots-spike.md`) proved:
  - A plain `roots/list` sent from a tool handler is refused by go-sdk v1.8.0 on that protocol.
  - A tool result with `InputRequests{"roots": ListRootsParams{}}` (multi round-trip, SEP-2322) works. Claude Code calls the tool again, 2 ms later, with `inputResponses.roots`. The model sees only the final reply.
  - The list holds the launch dir, then `--add-dir` folders, then `permissions.additionalDirectories`, as `file://` URIs.
- go-sdk v1.8.0 has `CallToolResult.InputRequests`/`RequestState` and `CallToolParams.InputResponses`/`RequestState`. `NewServer` always installs `serverMultiRoundTripMiddleware` (`server.go:273`). On a protocol older than `2026-07-28`, it fulfils the same `InputRequests` with a plain `roots/list` and calls the handler again, so a handler needs one form only. On that path the call has no cmgo timeout, and a client error fails the tool call. This is accepted: Claude Code uses `2026-07-28`.
- Joining `ChunkMarkdown` chunks loses a few dozen bytes per document (blank lines between sections). Joining `ChunkSpans` chunks gives the text back byte for byte. Measured on README.md, CLAUDE.md and the PR 2 spec.
- The session scratchpad is documented in `code.claude.com/docs/en/claude-directory.md` ("Session scratchpad directory"): `/private/tmp/claude-<uid>/<project>/<session id>/scratchpad/`, moved by `CLAUDE_CODE_TMPDIR`. It needs no permission prompt and is not in `roots/list`.

## 1. Scope

| Item | Gap ids |
|---|---|
| `ctx_index` `path`: one file, or a folder walked with nested `.gitignore` | T1, T2 |
| `ctx_index` `content` | T1 |
| Allowed roots for `ctx_index` `path` and `ctx_execute` `file`: worktree, sibling worktrees, host roots, session scratchpad | C14 |
| `ctx_search` zero-hit line with no stored source gains v2's `ctx_index` hint | follow-up from 2b (`V2-KNOWN-DIFFS` row `unknown-no-sources`) |

Not in this PR:
- The `decision` label rename (`U:index.ts userLabel`). It goes with PR 4's decisions.
- v2's chunker. That is PR 6.
- The `url` branch keeps 2a's behavior: cmgo's fetcher, and `source` used as the label.

No schema migration. `source_text` already exists (2b migration 7).

## 2. `ctx_index`

### 2.1 Schema and description

Fields: `path`, `content`, `url`, `source`, all optional strings. The strict check rejects unknown fields as in 2a. `url` keeps its 2a checks.

Description, verbatim from `P:tools/ctx_index.md`:

```
Example: `ctx_index({path:"docs/api.md"})`. Required: one of path, content, url.
Stores content so it can be searched later: a local file or folder (nested .gitignore files are respected), raw text, or a URL, which is fetched and converted to Markdown. Use it for documentation or large files you will query more than once, then use ctx_search instead of reading the content again. Returns the source label and how many chunks were stored.
```

Title: v2 tools have none, so `ctx_index` keeps a cmgo title, now `Index File, Folder, Text or URL`.

### 2.2 Handler, in order (`U:index.ts:146-190`)

1. **Exactly one input.** A field counts as given when it is present, even if empty. Not exactly one gives v2's `ONE_OF_INPUT` line, `Pass exactly one of path, content, url. Fix: drop the extra field.`, with v2's framing as the golden shows it, and `isError`.
2. **Items.** Each branch produces the texts to store:
   - `content`: one item. Label: `source`, else `content`. Kind: `md` when the text has a fenced block or an ATX heading line (port `U:index/chunk.ts:154 hasMdStructure`), else `text`.
   - `path`: §2.3.
   - `url`: unchanged from 2a.
3. **Store.** Items are stored one at a time; a folder never holds every file in memory. A file that is not valid UTF-8 is skipped. Each stored item replaces any source with the same `(project, worktree, label)`, as `Index` does today. Chunking and stored text follow §5.
4. **Reply** (`U:index.ts:176-182`), cut to `OUTPUT_CAP`:
   - The form depends only on the count stored, as in v2 (`sources === 1 && lastId > 0`). It does not depend on whether the input was a file or a folder.
   - `from` is the label of the only item when the branch produced one item: the file, or a folder whose walk found one file. When there were several items, `from` is the path label of the folder as given.
   - Exactly one source stored: `Indexed 1 source(s), <n> chunk(s) from s<id>. <indexedLabelLine(from)>`. When a single file was stored under a given `source`, add ` (file: <path label>)`. A folder whose walk found several files but stored only one (the rest skipped) also takes this form, with the folder label.
   - Any other count: `Indexed <k> source(s), <n> chunk(s) from <shownLabel(from)>.`
5. **Stats.** `ctx_index` raw bytes are the bytes read (files, content or body), as 2a counts the URL body.

### 2.3 `path` branch

1. **Resolve.** A relative path is joined to the project dir, the shell's cwd, as `ctx_execute` `file` is today (Q50). v2 joins it to the worktree; the two differ only when the project dir is a subdir.
2. **Containment** (§4). The realpath must be inside an allowed root. Otherwise:
   - If the path does not exist and its nearest existing parent is inside an allowed root, reply `Invalid argument path. Fix: pass an existing file or folder.` (`isError`).
   - Anything else replies v2's `OUTSIDE_ROOT` line (Q49): `Path <p> is outside the project and the folders added to this session. Fix: use a path inside <root>, or add its folder to the session (Claude Code /add-dir, Codex --add-dir).` Here `<p>` is the path as given and `<root>` is the worktree. The reply never tells whether an outside path exists.
   - A `Read(...)` allow rule still admits an outside path, as today. The text does not mention it.
3. **Deny rules.** For a file, a `Read(...)` deny match replies cmgo's deny text, as `ctx_execute` `file` does today. In a folder walk, a file that matches a deny rule is skipped without a word (Q51).
4. **Labels.** The label is the path relative to the worktree, with `/` separators (`U:index.ts:82-96`). For a file in a host root outside the worktree, this is a `../` path, as in v2. A single file with `source` is stored under `source`; its path label goes in the ` (file: ...)` part.
5. **Folder.** Walked as §3. Each file becomes one item.

## 3. Folder walk (port of `U:index/walk.ts`)

- The walk starts at the folder's realpath. Its containment root is the allowed root that holds the folder.
- `.git` entries are skipped by name.
- Unreadable subdirs are skipped. There is no count or size cap (Q47).
- **`.gitignore`.** Each folder's `.gitignore` adds rules on top of its parent's, based at that folder.
  - Rule syntax:
    - A trailing `\r` is dropped.
    - Trailing spaces are trimmed unless escaped.
    - A leading `#` makes a comment, and `\#` or `\!` is a literal.
    - `!` negates.
    - A trailing `/` means directories only.
    - A leading `/` anchors the rule at its base. Otherwise the rule matches at any depth below the base.
  - Pattern segments:
    - `*` and `?` match within one segment, and `\x` is a literal.
    - `**` matches zero or more segments.
    - A trailing `**` matches one or more, so `build/**` keeps `build` walkable for a later `!build/keep.txt`.
  - The last matching rule wins. An excluded directory is not entered.
- **Symlinks.**
  - A dangling link is skipped.
  - A link whose target is outside the walk's containment root is skipped.
  - Host roots are never asked during a walk. A link in a folder under root 1 whose target sits in a host root is skipped.
  - A directory already on the walk (by realpath) is not entered twice.
- **Order.** Directory segments first, compared segment by segment; then the file name; plain byte order (`compareFound`).

## 4. Allowed roots (C14, Q44, Q45)

One check serves `ctx_index` `path` and `ctx_execute` `file`. A path is inside when its realpath has every component of an allowed root's realpath, in order. There is no lexical pre-check, so a path spelled `/tmp/...` is inside a root spelled `/private/tmp/...`. An empty, relative or unresolvable root admits nothing. The comparison folds case on darwin, as `isPathInsideProject` does today. It is never a string-prefix check.

Allowed roots, numbered below. They are checked in the order 1, 2, 4, then the `Read()` allow exception. Root 3 is asked last, only when all of those miss:
1. **The worktree.** This is the dir holding `.git`, else the project dir.
   - `config.Identity.Worktree` is lowercased on darwin (it is a store key), so it is not used as a path.
   - `Config` gains `WorktreeDir`: the same dir in its on-disk spelling. It is the nearest ancestor of `ProjectDir`, as given, whose realpath's `NormalizeProject` form equals `Worktree`, else `ProjectDir`. (`Worktree` comes from a realpath, so a project under `/tmp` → `/private/tmp` needs the realpath to match.)
   - Labels (§2.3 step 4) and the `<root>` of the error line use `WorktreeDir`.
2. **The other worktrees of the same repo.** No git process runs.
   - Membership first (whole-branch review): the current worktree must belong to the repo, else root 2 is empty. Either its realpath is `dirname(commondir)` (it is the main worktree), or its gitdir is `<commondir>/worktrees/<name>` and that entry's `gitdir` file resolves to the current `<worktree>/.git`. Without this, a planted `commondir` or `gitdir:` line naming another repo would admit that repo and its worktrees.
   - The main worktree: `dirname(commondir)`, when the common dir's base name is `.git`. This matters when working from a linked worktree.
   - Each linked worktree: for each entry `<commondir>/worktrees/<name>/`, read its `gitdir` file. The file names `<worktree>/.git`, and the worktree is that file's dir.
   - The entry is used only when git's back-pointer agrees: `<worktree>/.git` is a file whose `gitdir:` line resolves to that same `<commondir>/worktrees/<name>`. A planted `gitdir` file alone grants nothing.
   - Every file is read with the 2b `firstLine` guard: a regular file of at most 4096 B.
   - This replaces v2's containment root (the repo's parent dir), which would admit sibling repos (Q45).
3. **Host roots**, asked through a multi round-trip tool result (spike, §0).
   - When: a path falls outside roots 1, 2 and 4 and outside the `Read()` allow exception, the call carries no `inputResponses.roots`, and the client declared `roots` (`req.Session.InitializeParams().Capabilities.RootsV2 != nil`; in go-sdk v1.8.0 `Capabilities.Roots` is a struct and never nil).
   - Then the handler returns `CallToolResult{InputRequests: {"roots": &ListRootsParams{}}, RequestState: "roots"}` and nothing else. The client calls the tool again with the answer.
   - On that second call, the handler runs from the start, with `inputResponses.roots` as the host roots. Only `file://` URIs are used, converted to paths. A missing or malformed answer counts as no host roots. The handler never asks a second time in one call.
   - Nothing runs before the roots decision: no fetch, no index, no exec. The first round is not recorded in `tool_stats`, so one tool call counts once.
   - No cache. An outside path costs one extra round trip, 2 ms in the spike, so a cache and its `list_changed` handling buy nothing.
   - The lookup lives in `internal/mcpserver`. The security check takes the extra roots as a parameter, so `cmgo-hook` links nothing new.
4. **The session scratchpad.**
   - Base dir: `$CLAUDE_CODE_TMPDIR`, else `/tmp`. Look under `claude-<uid>` for one `<slug>` that holds `<session id>/scratchpad`.
   - Every step (`claude-<uid>`, `<slug>`, `<session id>`, `scratchpad`) must be a real directory, not a link, owned by this uid (`lstat`), as `src/entries/server.ts:159-200` does.
   - The session id comes from `Deps` (the 2b session lookup). It must be non-empty, not `.` or `..`, and contain no `/`.
   - A found dir is kept per session id. Other sessions' scratchpads stay outside.

The `Read(...)` allow exception sits between root 4 and root 3, as above. The deny rules then apply, unchanged.

**`ctx_execute` `file` through this check** (`U:execute.ts:88-97, 178-184`):
- A relative `file` joins to the project dir (Q50).
- Containment is decided by the nearest existing ancestor, so a `file` that does not exist yet but would sit inside an allowed root is allowed. The code runs and sees `CTX_FILE`. This is not `INVALID_ARGS`, unlike `ctx_index` `path`.
- Outside every allowed root (and with no `Read()` allow match), the reply is the `OUTSIDE_ROOT` line with `<p>` = `file` as given and `<root>` = `WorktreeDir`, with `isError`.
- Deny rules and their text are unchanged from PR 1.

**The host-roots fact is proven** by the 2026-12-05 spike (§0): Claude Code answers the input-request form with the launch dir, `--add-dir` and `additionalDirectories`. A plain `roots/list` is refused on its protocol, so root 3 uses the input-request form only.

## 5. Chunking and stored text (Q46, Q48)

| Input | Chunker | `source_text` |
|---|---|---|
| `.md` file, or `content` with markdown structure | `ChunkMarkdown` | the text, so the ordered read is exact |
| `.html` / `.htm` file | `fetch.HTMLToMarkdown`, then `ChunkMarkdown` | the converted Markdown |
| any other text, file or `content` | `ChunkSpans` | none (the chunks join back exactly) |
| `url` | unchanged from 2a | none |

- An HTML file keeps no raw copy, and there are no `(raw)` or "No readable text" notes (Q48). This matches cmgo's URL branch.
- The chunks and the `source_text` row are written in the same transaction as the source row. Replacing a source drops its old text through the 2b delete trigger.

This extends Q37 (raw text for Bash only) to user-requested Markdown and HTML indexing. No write happens while idle.

## 6. `ctx_search` follow-up

The zero-hit reply for an unknown source when no source is stored gains v2's third line (`U:search.ts:100`):

```
ctx_index stores one: ctx_index({content:"...", source:<JSON of the given source>}).
```

The `V2-KNOWN-DIFFS.md` row `unknown-no-sources` is removed, and `q-unknown-empty` matches byte for byte.

## 7. Goldens and tests

**v2 goldens.** Add a third set to `tools/golden-gen/gen-v2.mjs`, `index`, written to `testdata/golden/v2-index.json`. It is generated by hand in the scratch copy as in 2a, with the scratch project holding the fixture files. The cases are chunk-independent replies only:
- `content` small enough for one chunk, plain and markdown, with and without `source`.
- `ONE_OF_INPUT` with none given and with two given. An unknown field.
- `path` to one small file, with and without `source` (the `(file: ...)` part).
- `path` missing inside the project (`INVALID_ARGS`), and `path` outside (`/etc/hosts`; `OUTSIDE_ROOT` with `<PROJ>` masked).
- A folder whose walk finds one file (the handle form with the file label), and a folder with one UTF-8 file and one non-UTF-8 file (one stored, so the handle form with the folder label).
- `ctx_execute` with `file` outside (`OUTSIDE_ROOT`) and with a missing `file` inside (runs).
- A folder of small files with a nested `.gitignore` (negation, a dir-only rule, `**`), a non-UTF-8 file and a link outside. Each file is one chunk in both engines, so the source and chunk counts compare.
- An empty folder.

`TestGoldenV2Index` replays them through the in-memory harness client, as `TestGoldenV2Search` does. That client declares `roots` with an empty list, so an outside path asks once, then gives `OUTSIDE_ROOT`. `q-unknown-empty` in the search set now matches.

**Unit tests:**
- Walker:
  - Every `.gitignore` rule form in §3, including a nested override and `!` re-include under `dir/**`.
  - Symlink loop, dangling link, link outside the root.
  - Sort order, and an unreadable dir.
- Allowed roots:
  - The worktree; from a linked worktree, the main worktree and a sibling linked worktree.
  - A `gitdir` entry whose worktree `.git` does not point back (ignored).
  - A `gitdir` file that is a FIFO or over 4096 B (ignored).
  - A project dir spelled in mixed case gives labels and `<root>` in that spelling.
  - Host roots, with an in-memory go-sdk client that has a roots handler: an outside path in a host root is indexed (the client retries once); an outside path not in any host root gives `OUTSIDE_ROOT` with no second ask; a path inside root 1 asks nothing.
  - A client without `roots` gets `OUTSIDE_ROOT` and no `InputRequests`.
  - A handler called with a nil request (no session) gives `OUTSIDE_ROOT`, with no ask and no nil dereference.
  - `tool_stats` counts one call for a two-round call.
  - Scratchpad found for the current session, and refused when a step is a symlink, not owned by this uid, or belongs to another session.
- `ctx_execute` `file` gives the same results through the shared check.
- Ordered read of an indexed `.md` file and of a `.txt` file joins back to the file byte for byte.
- Deny: a denied single file gives the deny text, and a denied file in a folder is skipped.

**Evidence:** `gofmt`, `go vet`, `go test`, the full `-race` tail, and the `cmgo-hook` deps check. `internal/security` is linked into the hook, so the PR also carries `bench/hook-latency.py` A/B against 2b at load < 5.

## 8. Rollout

- No migration, so no backup step beyond the one the 2a+2b install already needs. PR 3 can be installed with 2a and 2b or after them.
- After `go install` and `cmgo install`, reconnect `/mcp`, so `serve` registers the new `ctx_index` schema.

## 9. Deliberate differences from v2

- Containment: worktree plus sibling worktrees, not the repo's parent dir (Q45).
- Relative paths join to the project dir, not the worktree (Q50).
- Host roots: the same input-request form as v2, but asked only for a path outside the other roots, and not cached.
- HTML files: cmgo's converter and no raw copy (Q48).
- The `url` branch: cmgo's fetcher, and `source` honoured as the label (2a).
- Chunking: cmgo's chunkers, plus `source_text` for Markdown and HTML (Q46), until PR 6.
- No `decision` label rename until PR 4.

## 10. Owner decisions (2026-12-05)

- **Q44.** The extra roots are the host's MCP roots plus the session scratchpad. (Approved as lazy, 2 s, cached until `list_changed`. The spike then showed a plain `roots/list` fails on Claude Code's protocol, so §4 root 3 uses the input-request form, uncached.) The `Read()` allow exception is kept. They apply to `ctx_index` `path` and `ctx_execute` `file`.
- **Q45.** The base root is the worktree plus the repo's sibling worktrees, read from files with no git process. v2's repo-parent root is not used.
- **Q46.** Markdown and HTML use `ChunkMarkdown` plus `source_text`. Other text uses `ChunkSpans`.
- **Q47.** No folder count or size cap, as in v2.
- **Q48.** HTML files go through cmgo's converter, with no raw copy.
- **Q49.** v2's `OUTSIDE_ROOT` and `INVALID_ARGS` lines replace the TS #852 text for both tools.
- **Q50.** Relative paths join to the project dir. Labels are relative to the worktree with `/`. A single file with `source` adds `(file: ...)`.
- **Q51.** A denied single file is an error. A denied file in a folder is skipped without a word.
- **Q52.** After the spike, host roots are asked through the input-request form (`InputRequests{roots}`), only for a path outside the other roots, with no cache and no timeout. A client without `roots` gets no ask (§4 root 3).
