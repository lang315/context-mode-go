// Generates testdata/golden/v2-tools.json from upstream context-mode v2.2.7
// handlers, called directly (no MCP host). Run by hand only, never from go test.
//
//   node gen-v2.mjs <scratch copy of the v2.2.7 clone> <output json>
//
// Setup (upstream surface spec §4, docs/.../pr2-facts-goldengen.md): Node
// 24.16; the clone copied into scratch with node_modules (zod@^4, htmlparser2,
// typescript, installed with --ignore-scripts) linked in; HOME,
// CLAUDE_CONFIG_DIR, CONTEXT_MODE_DATA_DIR and CLAUDE_PROJECT_DIR in scratch.
// The script writes src/prompt/_generated.ts into the scratch copy only.
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const [up, out] = process.argv.slice(2).map((p) => resolve(p));
if (!up || !out) {
  console.error("usage: node gen-v2.mjs <v2 scratch copy> <output json>");
  process.exit(2);
}
const proj = process.env.CLAUDE_PROJECT_DIR;
if (!proj) {
  console.error("CLAUDE_PROJECT_DIR must point at a scratch project dir");
  process.exit(2);
}

// The prompt module v2's build/build.mjs writes (build.mjs:172-185), from the raw .md files.
const prompt = (rel) => readFileSync(join(up, "src/prompt", rel), "utf8");
const { TOOL_ORDER } = await import(pathToFileURL(join(up, "src/core/contracts/constants.ts")).href);
writeFileSync(
  join(up, "src/prompt/_generated.ts"),
  [
    'import type { TOOL_ORDER } from "../core/contracts/constants.ts";',
    `export const INSTRUCTIONS: string = ${JSON.stringify(prompt("instructions.md"))};`,
    "export const TOOL_DESCRIPTIONS: Readonly<Record<(typeof TOOL_ORDER)[number], string>> = Object.freeze({",
    ...TOOL_ORDER.map((t) => `  ${t}: ${JSON.stringify(prompt(`tools/${t}.md`))},`),
    "});",
    `export const READ_DENY_TEMPLATE: string = ${JSON.stringify(prompt("hooks/read-deny.md"))};`,
    `export const READ_DENY_RANGE_TEMPLATE: string = ${JSON.stringify(prompt("hooks/read-deny-range.md"))};`,
    "",
  ].join("\n"),
);

const { TOOLS, checkCall } = await import(pathToFileURL(join(up, "src/core/tools/registry.ts")).href);
const tool = (name) => TOOLS.find((t) => t.name === name);

const sh = (code, extra = {}) => ({ language: "shell", code, ...extra });
const cases = [
  ["x-bare", "ctx_execute", sh("echo hi")],
  ["x-empty", "ctx_execute", sh("true")],
  ["x-fail", "ctx_execute", sh("echo out; echo err >&2; exit 3")],
  ["x-soft", "ctx_execute", sh("exit 1")],
  ["x-summary", "ctx_execute", sh("echo hi", { summary: true })],
  ["x-timeout", "ctx_execute", sh("sleep 5", { timeoutMs: 200 })],
  ["x-bg", "ctx_execute", sh("sleep 30", { background: true })],
  ["s-unknown", "ctx_execute", sh("x", { foo: 1 })],
  ["s-missing-lang", "ctx_execute", { code: "echo hi" }],
  ["s-empty", "ctx_execute", {}],
  ["s-t0", "ctx_execute", sh("x", { timeoutMs: 0 })],
  ["s-tbig", "ctx_execute", sh("x", { timeoutMs: 700000 })],
  ["s-tstr", "ctx_execute", sh("x", { timeoutMs: "5" })],
  ["s-tfrac", "ctx_execute", sh("x", { timeoutMs: 1.5 })],
  ["s-code-empty", "ctx_execute", sh("")],
  ["s-bg-str", "ctx_execute", sh("x", { background: "yes" })],
  ["s-intent-null", "ctx_execute", sh("x", { intent: null })],
  ["s-cwd", "ctx_execute", sh("x", { cwd: "/" })],
  ["b-answer", "ctx_batch", { commands: ["echo alpha", "echo beta"], queries: ["alpha"] }],
  ["b-footer", "ctx_batch", { commands: ["seq 1 3000"], queries: ["zzz-none"] }],
  ["b-exit", "ctx_batch", { commands: ["echo a", "exit 4"], queries: ["a"] }],
  ["b-empty-cmds", "ctx_batch", { commands: [], queries: ["a"] }],
  ["b-no-queries", "ctx_batch", { commands: ["echo a"] }],
  ["b-cwd", "ctx_batch", { commands: ["echo a"], queries: ["a"], cwd: "/" }],
];

const results = [];
for (const [id, name, input] of cases) {
  // A fresh DB per case (tests/prd9-sandbox.test.mjs:114); code runs in the scratch project.
  const root = mkdtempSync(join(tmpdir(), "cm-v2gen-"));
  const key = "1".repeat(16);
  mkdirSync(join(root, "projects", key), { recursive: true });
  const ctx = {
    project: { projectKey: key, projectDir: proj, dbPath: join(root, "projects", key, "context.db"), worktree: proj, containmentRoot: proj, agent: "claude-code", source: "env:CLAUDE_PROJECT_DIR" },
    sessionId: "gen",
    turn: 1,
    signal: new AbortController().signal,
  };
  const t = tool(name);
  const checked = checkCall(t, input);
  let text, isError;
  if (!checked.ok) {
    text = checked.line;
    isError = true;
  } else {
    const reply = await t.handler(checked.data, ctx);
    text = reply.text;
    isError = reply.isError;
  }
  const pid = /pid (\d+)/.exec(text);
  if (id === "x-bg" && pid) {
    try { process.kill(-Number(pid[1]), "SIGKILL"); } catch { try { process.kill(Number(pid[1]), "SIGKILL"); } catch {} }
  }
  text = text.split(proj).join("<PROJ>").replace(/pid \d+/g, "pid <PID>");
  results.push({ id, tool: name, input, text, isError });
  rmSync(root, { recursive: true, force: true });
}

writeFileSync(out, JSON.stringify({ upstream: "v2.2.7", cases: results }, null, 2) + "\n");
console.log(`wrote ${results.length} cases to ${out}`);
