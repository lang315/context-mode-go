# v2.2.7 golden-gen feasibility (read-only; UP = scratchpad/upstream-v2)

## 1. package.json
- engines node >=24.15.0 (package.json). Machine has v22.23.4 default; ~/.nvm has v20.20.0, v22.23.1, v22.23.4, v24.16.0 -> 24.16.0 satisfies.
- No "dependencies" at all. devDependencies only: @clack/prompts, @modelcontextprotocol/sdk ^1.26, @modelcontextprotocol/server 2.3.1, @types/node, esbuild 0.24.0, htmlparser2 ^12, toml-eslint-parser 1.0.3, typescript ^5.7, zod ^3.25 (src uses zod v4 API `z.core.$ZodRawIssue`, search.ts:19; MCP server 2.3.1 likely brings zod 4 -- check on install).
- Native modules: none needing build scripts except esbuild (postinstall only picks the platform binary; src is not bundled for tests). No package-lock.json in clone.
- scripts: build = node scripts/v1-upgrade-stop.mjs (prints message, exit 1, writes nothing); build:release = node build/build.mjs; typecheck, gate, e2e. NO postinstall/prepare.
- Runs .ts directly: tests import "../src/core/tools/*.ts" from .mjs files (Node 24 native type stripping; tsconfig allowImportingTsExtensions, noEmit). No build step, no tsx.
- `npm install --ignore-scripts` skips only esbuild's install script; irrelevant for direct handler calls. Deps actually needed at runtime for handlers: zod (tools schemas), htmlparser2 (src/core/index/html-text.ts:5, for ctx_index url/HTML), typescript (tests/prd8 only; src/core/tools/stats.ts imports `ts` from "typescript" -- stats only, ~ctx_stats). MCP SDK only for src/entries/server.ts.

## 2. Test harness (no live host needed)
- tests/prd9-sandbox.test.mjs:114-126, 139:
  import { ctxExecute } from "../src/core/tools/execute.ts";
  ctx = { project:{projectKey:"1".repeat(16), projectDir:join(root,"projects",key), dbPath:join(...,"context.db"), worktree:root, containmentRoot:root, agent:"claude-code", source:"env:CLAUDE_PROJECT_DIR"}, sessionId:"s1", turn:1, signal:new AbortController().signal }
  const out = await ctxExecute.handler({ language:"shell", code:"echo hi" }, ctx);   // ToolReply (isError, text content)
- ctx_search: tests/0002-store.test.mjs:1271, 0009-compaction-memory.test.mjs:1237: `import { ctxSearch } from "../src/core/tools/search.ts"; await ctxSearch.handler({ queries:["deploy"] }, ctx)`.
- ctxIndex.handler({content,source}|{path}|{url}, ctx) (0009:1213; tests/prd8:190); ctxBatch.handler (prd9:433); ctxPurge.handler({}, ctx) (prd12-stats-purge:511). All are Object.freeze'd defs with .handler(input, ctx).
- Handlers validate? Schemas exported (ctxSearchSchema etc.); tests call handler directly with raw objects.

## 3. Storage and paths
- node:sqlite built in (DatabaseSync; src/core/contracts/constants.ts:746 SQLITE_MODULE). No better-sqlite3. Needs Node with node:sqlite (22.5+ flag / 24 stable) -> use 24.16.0.
- DB path = ctx.project.dbPath (caller supplies in handler tests -> fully isolated). Real resolution: src/core/project/config-dir.ts:232-243: CONTEXT_MODE_DATA_DIR (DATA_DIR_ENV, constants.ts:219) else $HOME/.context-mode; projects/<key>/context.db.
- Env vars read by store/project/tools/sandbox code: HOME, USERPROFILE, HOMEDRIVE, HOMEPATH, CONTEXT_MODE_DATA_DIR, CLAUDE_CONFIG_DIR, CLAUDE_PROJECT_DIR, CODEX_HOME, COPILOT_HOME, GEMINI_CLI_HOME, KIRO_HOME, OPENCODE_CONFIG_DIR, XDG_CONFIG_HOME, XDG_DATA_HOME, PI_CONFIG_DIR, PI_CODING_AGENT_DIR, APPDATA. Also CTX_REPLACE_TRIGGER_BYTES (constants.ts:34), CLAUDE_CODE_SESSION_ID (:211), proxy vars (fetch.ts ~302), CM_HOOK_FAULT (hooks only). Sandbox child env built in src/core/sandbox/env.ts.
- ctx_search reads Claude auto-memory (src/core/index/auto-memory.ts: host memory files under CLAUDE_CONFIG_DIR/projects/...) READ-ONLY -> set CLAUDE_CONFIG_DIR + HOME to scratch to avoid leaking real memory into output.

## 4. Writes outside data dir
- Handlers: none found writing ~/.claude/settings.json/plugins (grep of tools/store/project/sandbox/server.ts only hits comments/path helpers in config-dir.ts). Setup/install writes live only in src/setup + src/cli (not reached by handlers). Hooks spool (src/core/hooks/spool.ts) only on hook entry.
- No postinstall. No telemetry/analytics hits in src/core. Network: only safeFetch for ctx_index url, to the user URL.
- ctx_index(url) caveat: safeFetch blocks loopback/private (src/core/sandbox/fetch.ts:20, 207) -> local fixture server unreachable. Tests use tests/e2e/_parity-net-shim.mjs (dns lookup of PARITY_HOST -> 203.0.113.7, http.request retargeted to 127.0.0.1); import it first (or NODE_OPTIONS=--import=). Reusable as-is. HTTPS needs separate handling (shim patches http only).
- ctx_execute runs real subprocesses (shell/js/python...) with cwd in project; use scratch dirs.

## 5. Machine
- default `node --version` = v22.23.4; ~/.nvm/versions/node: v20.20.0 v22.23.1 v22.23.4 v24.16.0.
- Upstream clone has no node_modules (not installed).

## Verdict: feasible with caveats
Caveats: need Node 24.16 (PATH override, not default); need npm install of zod, htmlparser2, typescript (plus MCP SDK only if driving stdio) -- network + a throwaway node_modules, outside the clone preferably; no lockfile so versions float (pin zod to what MCP server 2.3.1 wants); url indexing needs the parity shim; outputs may embed tmp paths/timestamps/session ids -> normalize.
## Proposed commands (not run)
  S=<scratch>; mkdir -p $S/home $S/data $S/proj $S/deps
  cd $S/deps && PATH=~/.nvm/versions/node/v24.16.0/bin:$PATH npm init -y && npm i --ignore-scripts zod@^4 htmlparser2@^12 typescript@^5.7   # deps in scratch, NOT in UP
  # NODE_PATH does not work for ESM; instead symlink: ln -s $S/deps/node_modules $UP/node_modules  (writes into clone dir; or copy the clone first)
  cp -R $UP $S/up && ln -s $S/deps/node_modules $S/up/node_modules
  HOME=$S/home CLAUDE_CONFIG_DIR=$S/home/.claude CONTEXT_MODE_DATA_DIR=$S/data CLAUDE_PROJECT_DIR=$S/proj \
    ~/.nvm/versions/node/v24.16.0/bin/node $S/gen.mjs   # gen.mjs imports $S/up/src/core/tools/{execute,batch,search,index,purge}.ts, builds ctx as in prd9-sandbox.test.mjs:114, calls .handler, writes replies to testdata
