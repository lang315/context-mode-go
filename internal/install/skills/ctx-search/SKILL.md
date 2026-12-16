---
name: ctx-search
description: |
  Search cmgo's knowledge base and session memory with ctx_search.
  Trigger: /ctx-search, or "what did we decide about ...", "find in the index ...".
user-invocable: true
---

# cmgo search

1. After a compaction or resume, call `mcp__cmgo__ctx_resume` first; its `more:` line lists the `ctx_search` queries for what did not fit.
2. Call the `mcp__cmgo__ctx_search` MCP tool. Put every related question in one `queries` array, each two to four specific technical terms.
3. Leave `scope` unset to search the current worktree. Pass `scope: "project"` for every worktree of the repo, or `scope: "session"` for this session only.
4. Pass `sort: "timeline"` for session memory: what was decided, tried or asked before, oldest first, across this session, prior sessions and Claude memory files. Page it with the `after` value the `more:` line gives.
5. Pass `source` when the user names an indexed label or a handle such as `s12`. With `queries: [""]` it reads that source whole, in order. With `queries: []` it shows the source's card.
6. When a reply ends in a `More:` line, call it as given: it carries the next `offset`. `offset` is for relevance order only.
7. A `Same as above: <source> (chunk N)` line names hits that an earlier query of the call already showed. When the top hit holds every query word the reply shows 3 hits, plus any further hits that hold every query word, up to 5; the rest stay behind `More:`.
8. Answer from the returned snippets and name their sources. Do not reread the raw files or pages they came from.
9. If nothing matches, say so. To add content, use `ctx_index` (a file, a folder, text or a URL) or `ctx_batch` for command output.

```json
{ "queries": ["token refresh", "auth middleware"] }
{ "queries": ["decision caching"], "sort": "timeline" }
{ "queries": [""], "source": "s12" }
{ "queries": ["retry"], "scope": "project", "offset": 5 }
```
