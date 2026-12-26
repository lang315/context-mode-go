---
name: ctx-purge
description: |
  Permanently delete cmgo data: one session's events and what it indexed, one
  indexed source, or the whole project's knowledge base and session events. Destructive, no undo.
  Trigger: /ctx-purge, "ctx purge", or "wipe / reset the knowledge base".
user-invocable: true
---

# cmgo purge

There are three scopes. Pass exactly one:

- **Session** (`session`): deletes that session's events and everything it indexed. Other sessions and what they indexed stay.
- **Source** (`source`): deletes one indexed source of the current project, by its label or its handle such as `s12`, with its chunks. Other sources stay.
- **Project** (`project: true`): deletes every indexed source and chunk of the current project, and the events of every session of the project.

## Steps

1. Ask the user which scope they want. For a session, get its id. For a source, get its label or handle.
2. Warn that the deletion cannot be undone. For the session and project scopes, say that indexed content must be fetched or indexed again to search it.
3. Only after the user confirms, call the `mcp__cmgo__ctx_purge` MCP tool:
   - session: `{ "confirm": true, "session": "<id>" }`
   - source: `{ "confirm": true, "source": "<label or handle>" }`
   - project: `{ "confirm": true, "project": true }`
4. Report the tool's message, which says how many rows were deleted.

`/clear` and `/compact` delete nothing; `ctx_purge` is the only way to delete cmgo data.
