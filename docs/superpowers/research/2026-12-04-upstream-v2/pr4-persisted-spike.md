# PR 4 spike: persisted Bash output in the PostToolUse hook (H5)

Date: 2026-12-05. Claude Code 2.1.337 on macOS. Two `claude -p` runs with the owner's OK, in a scratch project, with `--setting-sources project` (so the live cmgo hooks did not run) and a scratch `--settings` file whose only hook was a Python PostToolUse hook on `Bash`. The prompt asked for one command, `seq 1 20000` (108,894 B of output).

## Run 1: what the hook receives

The hook logged the shape of `tool_response`:

```
{"event": "PostToolUse", "tool": "Bash", "resp_type": "dict",
 "keys": ["interrupted", "isImage", "noOutputExpected", "persistedOutputPath", "persistedOutputSize", "stderr", "stdout"],
 "persistedOutputPath": "/Users/lang/.claude/projects/<project slug>/<session id>/tool-results/b8oo9ibx0.txt",
 "persistedOutputSize": 108894, "stdout_len": 30000, "path_exists": true, "file_len": 108894,
 "session_id": "<session id>"}
```

Facts:

- `tool_response` is an object, and it carries `persistedOutputPath` (string) and `persistedOutputSize` (number, the file size in bytes).
- The path has the form `<claude dir>/projects/<project slug>/<session id>/tool-results/<file>`. Its session id component equals the hook's `session_id`.
- The file exists when the hook runs and holds the whole output.
- `stdout` in the hook payload holds the first 30,000 characters, not the 2 KB preview the model sees.

## Run 2: replacing a persisted output

The hook returned `hookSpecificOutput.updatedToolOutput` with `stdout: "SPIKE-REPLACED marker 4242"`, `stderr: ""`, `interrupted: false` and `isImage: false` whenever `persistedOutputPath` was set. The model reported that the tool result was exactly `SPIKE-REPLACED marker 4242`, with no truncation notice and no saved-file path.

Facts:

- A replacement is honoured for a persisted output.
- Claude Code then shows only the replacement: its own preview and file path are gone. A replacement must name the file itself if the model is to find it.

## Consequence for current cmgo

`compactBash` skips an output only when `len(output) > compact.MaxBytes` (30,000). A persisted output arrives with a 30,000-character `stdout`, so an ASCII one is not skipped: cmgo compacts and indexes the first 30,000 B only, and its replacement drops Claude Code's file path. The rest of the output is then neither searchable nor reachable by the model. PR 4 (H5) fixes this.
