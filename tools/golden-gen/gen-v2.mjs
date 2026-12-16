// Generates testdata/golden/v2-tools.json (case set "tools", the default),
// v2-search.json (case set "search"), v2-index.json (case set "index") or
// v2-state.json (case set "state") from upstream context-mode v2.2.7 code,
// called directly (no MCP host). Run by hand only, never from go test.
//
//   node gen-v2.mjs <scratch copy of the v2.2.7 clone> <output json> [tools|search|index|state]
//
// Setup (upstream surface spec §4, docs/.../pr2-facts-goldengen.md): Node
// 24.16; the clone copied into scratch with node_modules (zod@^4, htmlparser2,
// typescript, installed with --ignore-scripts) linked in; HOME,
// CLAUDE_CONFIG_DIR, CONTEXT_MODE_DATA_DIR and CLAUDE_PROJECT_DIR in scratch.
// The script writes src/prompt/_generated.ts into the scratch copy only.
import { mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const [up, out] = process.argv.slice(2, 4).map((p) => resolve(p));
const set = process.argv[4] ?? "tools";
if (!up || !out || !["tools", "search", "index", "state"].includes(set)) {
  console.error("usage: node gen-v2.mjs <v2 scratch copy> <output json> [tools|search|index|state]");
  process.exit(2);
}
const proj = process.env.CLAUDE_PROJECT_DIR;
if (!proj) {
  console.error("CLAUDE_PROJECT_DIR must point at a scratch project dir");
  process.exit(2);
}

// The state set (PR 4 plan, Task 0): renderState from src/core/compaction/render.ts,
// called on journal rows with no DB and no tool handler. A row in shorthand is
// {seq, kind, key?, path?, body?, tool?, ok?}; it is filled to a full JournalRow
// of session "s1" at turn 0. "bulk" is stored as {bulk: 10000} and rebuilt by
// the Go test with the same formula.
if (set === "state") {
  const { renderState } = await import(pathToFileURL(join(up, "src/core/compaction/render.ts")).href);
  const row = (r) => ({
    seq: r.seq, session_id: "s1", worktree: null, agent: null, kind: r.kind, tool: r.tool ?? null,
    key: r.key ?? null, path: r.path ?? null, ok: r.ok ?? 1, exit_code: null, bytes: null, body: r.body ?? "",
    turn: 0, sandbox_bytes: null, returned_bytes: null, created_at: null, accessed_at: null,
  });
  const range = (a, b) => Array.from({ length: b - a + 1 }, (_, i) => a + i);
  const bulkRow = (i) => {
    switch (i % 4) {
      case 0: return { seq: i, kind: "prompt", body: `request number ${i} about module ${i % 37}` };
      case 1: return { seq: i, kind: "edit", path: `internal/pkg${i % 23}/file${i % 41}.go` };
      case 2: { const key = `Which option for item ${i % 19}?`; return { seq: i, kind: "decision", key, body: `Q: ${key} → A: choice ${i % 5}` }; }
      default: return { seq: i, kind: "edit", path: `cmd/tool${i % 7}/main.go` };
    }
  };
  // A decision row whose line "decided #<seq>: <body>" is exactly `bytes` B (at most POINTER_MIN = 640).
  const dec = (seq, key, bytes) => {
    const head = `Q: ${key} → A: `;
    const pad = bytes - Buffer.byteLength(`decided #${seq}: ${head}`, "utf8");
    if (pad < 1 || bytes > 640) throw new Error(`dec ${seq}: bad size`);
    return { seq, kind: "decision", key, body: head + "a".repeat(pad) };
  };
  const longKey = "long key " + "q".repeat(290) + "?";
  const stateCases = [
    ["formats", [
      { seq: 1, kind: "prompt", body: "first ask\nmore text" },
      { seq: 2, kind: "index", key: "docs-a" },
      { seq: 3, kind: "edit", path: "b.ts" },
      { seq: 4, kind: "edit", path: "a.ts" },
      { seq: 5, kind: "edit", path: "b.ts" },
      { seq: 6, kind: "cmd", tool: "Bash", key: "Bash:npm test", ok: 0 },
      { seq: 7, kind: "prompt", body: "fix it\r\nnow" },
    ]],
    ["decisions", [
      { seq: 1, kind: "decision", key: "deploy?", body: "Q: deploy? → A: Yes" },
      { seq: 2, kind: "edit", path: "a.ts" },
      { seq: 3, kind: "prompt", body: "first ask" },
      { seq: 4, kind: "prompt", body: "go" },
    ]],
    ["repeats", [
      { seq: 1, kind: "decision", key: "db?", body: "Q: db? → A: SQLite" },
      { seq: 2, kind: "edit", path: "x.go" },
      { seq: 3, kind: "edit", path: "x.go" },
      { seq: 4, kind: "decision", key: "db?", body: "Q: db? → A: Postgres" },
      { seq: 5, kind: "edit", path: "x.go" },
      { seq: 6, kind: "edit", path: "x.go" },
      { seq: 7, kind: "prompt", body: "\n\n  lead blank\nsecond" },
    ]],
    ["pointer-now", [
      { seq: 1, kind: "edit", path: "a.ts" },
      { seq: 2, kind: "prompt", body: "p" + "x".repeat(700) },
    ]],
    ["pointer-asked", [
      { seq: 1, kind: "prompt", body: "é".repeat(1000) },
      { seq: 2, kind: "prompt", body: "now" },
    ]],
    ["utf8", [
      { seq: 1, kind: "prompt", body: "sửa lỗi đăng nhập 🙂" },
      { seq: 2, kind: "edit", path: "dür/ü.go" },
      { seq: 3, kind: "prompt", body: "检查 测试" },
    ]],
    ["more", [
      ...range(1, 60).map((i) => ({ seq: i, kind: "edit", path: "src/" + "d".repeat(60) + `/file${i}.go` })),
      ...range(61, 80).map((i) => {
        const key = `Question number ${i} about a long topic name?`;
        return { seq: i, kind: "decision", key, body: `Q: ${key} → A: choice ${i}` };
      }),
      { seq: 81, kind: "prompt", body: "go" },
    ]],
    // Three decisions fit, two are skipped, and their keys fill more: (spec §3.3 step 7).
    ["more-queries", [
      dec(1, 'say "hi" é?', 560), dec(2, "k2?", 560), dec(3, "k3?", 560), dec(4, "k4?", 560), dec(5, "k5?", 560),
      { seq: 6, kind: "prompt", body: "go" },
    ]],
    // The lowest-seq skipped query does not fit, so step 7 stops there, though k2? would fit.
    ["more-break", [
      dec(1, longKey, 630), dec(2, "k2?", 560), dec(3, "k3?", 560), dec(4, "k4?", 560), dec(5, "k5?", 560),
      { seq: 6, kind: "prompt", body: "go" },
    ]],
    ["bulk", { bulk: 10000 }],
  ];
  // Room left in a block: the wrapper and the empty more: line are reserved, so 2048 - bytes = budget - used.
  const left = (text) => 2048 - Buffer.byteLength(text, "utf8");
  const queryBytes = (q) => Buffer.byteLength(JSON.stringify([q]), "utf8") - 2;
  const checks = {
    "more-queries": (text) => {
      const m = /\nmore: [^\n]*ctx_search\(queries:(\[.*\]), scope:"session"\)\n/.exec(text);
      if (!m || m[1] === "[]" || !m[1].includes('\\"hi\\"')) throw new Error('more-queries: more: has no \\"hi\\" query');
    },
    "more-break": (text) => {
      if (!text.includes('queries:[], scope:"session")')) throw new Error("more-break: more: is not empty");
      if (text.includes("Q: k2? →")) throw new Error("more-break: k2? was taken");
      if (queryBytes("k2?") > left(text)) throw new Error("more-break: k2? would not fit on its own");
      if (queryBytes(longKey) <= left(text)) throw new Error("more-break: the long key would fit");
    },
  };
  const results = [];
  for (const [id, spec] of stateCases) {
    const rows = Array.isArray(spec) ? spec : range(1, spec.bulk).map(bulkRow);
    if (rows[rows.length - 1].kind === "index") throw new Error(id + ": last row is an index row; upto would differ from cmgo's");
    const full = rows.map(row);
    const plain = renderState(full, 0, undefined, "");
    const prefixed = renderState(full, 0, undefined, "mcp__cmgo__");
    for (const [name, text] of [["plain", plain], ["prefixed", prefixed]]) {
      if (Buffer.byteLength(text, "utf8") > 2048) throw new Error(`${id}: ${name} is over 2,048 B`);
      checks[id]?.(text);
    }
    results.push(Array.isArray(spec) ? { id, rows, plain, prefixed } : { id, bulk: spec.bulk, plain, prefixed });
  }
  writeFileSync(out, JSON.stringify({ upstream: "v2.2.7", cases: results }, null, 2) + "\n");
  console.log(`wrote ${results.length} cases to ${out}`);
  process.exit(0);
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
const toolCases = [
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

// The search set (upstream surface 2b plan, Task 0). setup entries are stored
// with v2's ctx_index {content, source} in session `session` (default "gen")
// on the case's fresh DB before the call; a "hook" case records
// REPLACE_HANDLE_LINE(...args). An input may be a function of the results so
// far (q-ordered-2 pages on from q-ordered-1).
let big = "";
for (let i = 1; i <= 2500; i++) big += "line " + String(i).padStart(4, "0") + " alpha\n";
big = big.slice(0, -1); // v2 stores a text without its final newline; the ordered read must join back to the input
const docs = [{ source: "docs", content: "alpha beta\n" }];
const bigSetup = [{ source: "big", content: big }];
const moreOffset = (text) => {
  const m = /\nMore: .*offset:(\d+)/.exec(text);
  return m === null ? null : Number(m[1]);
};
const searchCases = [
  ["q-zero", "ctx_search", { queries: ["qqqzzz"] }],
  ["q-zero-offset", "ctx_search", { queries: ["qqqzzz"], offset: 5 }],
  ["q-blank-source", "ctx_search", { queries: ["qqqzzz"], source: "  " }],
  ["q-unknown", "ctx_search", { queries: ["alpha"], source: "nope" }],
  ["q-unknown-empty", "ctx_search", { queries: ["alpha"], source: "nope" }, []],
  ["q-wider", "ctx_search", { queries: ["alpha"], scope: "session", source: "docs" }, [{ ...docs[0], session: "other" }]],
  ["q-collision", "ctx_search", { queries: [""], source: "s2" }, [{ source: "s2", content: "one\n" }, { source: "docs", content: "two\n" }]],
  ["q-handle", "ctx_search", { queries: [""], source: "s1" }],
  ["q-ordered-1", "ctx_search", { queries: [""], source: "big" }, bigSetup],
  ["q-ordered-2", "ctx_search", (r) => ({ queries: [""], source: "big", offset: moreOffset(r.get("q-ordered-1").text) }), bigSetup],
  ["q-past-end", "ctx_search", { queries: [""], source: "big", offset: 999999 }, bigSetup],
  ["q-args-offset", "ctx_search", { queries: ["a"], sort: "timeline", offset: 3 }],
  ["q-args-after", "ctx_search", { queries: ["a"], after: 5 }],
  ["s-q-limit", "ctx_search", { queries: ["a"], limit: 3 }],
  ["s-q-scope", "ctx_search", { queries: ["a"], scope: "all" }],
  ["s-q-offset", "ctx_search", { queries: ["a"], offset: -1 }],
  ["p-no-scope", "ctx_purge", {}],
  ["p-many", "ctx_purge", { session: "a", source: "b" }],
  ["h-line", "hook", ["ls -la", "s5", 17006]],
];
// The index set (upstream index plan, Task 0). The fixture tree is written
// under the scratch project before any case, in this order; the JSON keeps it
// so the Go test can recreate it. Each case runs on a fresh DB.
const fixtures = [
  { path: "ix/one.txt", text: "alpha one\n" },
  { path: "ix/doc.md", text: "# Title\nbody\n" },
  { path: "ix/empty.txt", text: "" },
  { path: "ix/single/only.txt", text: "only\n" },
  { path: "ix/mixed/good.txt", text: "good\n" },
  { path: "ix/mixed/bad.bin", b64: Buffer.from([0xff, 0xfe, 0x00]).toString("base64") },
  { path: "ix/emptydir", dir: true },
  { path: "ix/tree/.gitignore", text: "*.log\nbuild/**\n!build/keep.txt\ncache/\n" },
  { path: "ix/tree/a.txt", text: "a\n" },
  { path: "ix/tree/x.log", text: "x\n" },
  { path: "ix/tree/build/keep.txt", text: "keep\n" },
  { path: "ix/tree/build/drop.txt", text: "drop\n" },
  { path: "ix/tree/cache/c.txt", text: "c\n" },
  { path: "ix/tree/sub/.gitignore", text: "!x.log\n" },
  { path: "ix/tree/sub/x.log", text: "sub\n" },
  { path: "ix/tree/bin.dat", b64: Buffer.from([0xff, 0xfe, 0x00]).toString("base64") },
  { path: "ix/tree/out", link: "/etc" },
];
const writeFixtures = () => {
  rmSync(join(proj, "ix"), { recursive: true, force: true });
  for (const f of fixtures) {
    const p = join(proj, f.path);
    if (f.dir) {
      mkdirSync(p, { recursive: true });
      continue;
    }
    mkdirSync(dirname(p), { recursive: true });
    if (f.link !== undefined) symlinkSync(f.link, p);
    else writeFileSync(p, f.b64 !== undefined ? Buffer.from(f.b64, "base64") : f.text);
  }
};
const indexCases = [
  ["c-plain", "ctx_index", { content: "alpha beta" }],
  ["c-source", "ctx_index", { content: "alpha beta", source: "notes" }],
  ["c-md", "ctx_index", { content: "# Title\nbody", source: "md" }],
  ["c-empty", "ctx_index", { content: "" }],
  ["one-none", "ctx_index", {}],
  ["one-two", "ctx_index", { path: "ix/one.txt", content: "x" }],
  ["unknown-field", "ctx_index", { content: "x", nope: 1 }],
  ["p-file", "ctx_index", { path: "ix/one.txt" }],
  ["p-file-source", "ctx_index", { path: "ix/one.txt", source: "mine" }],
  ["p-md", "ctx_index", { path: "ix/doc.md" }],
  ["p-empty-file", "ctx_index", { path: "ix/empty.txt" }],
  ["p-missing", "ctx_index", { path: "ix/nope.txt" }],
  ["p-outside", "ctx_index", { path: "/etc/hosts" }],
  ["p-single", "ctx_index", { path: "ix/single" }],
  ["p-mixed", "ctx_index", { path: "ix/mixed" }],
  ["p-tree", "ctx_index", { path: "ix/tree" }],
  ["p-emptydir", "ctx_index", { path: "ix/emptydir" }],
  ["x-file-outside", "ctx_execute", sh("echo ok", { file: "/etc/hosts" })],
  ["x-file-missing", "ctx_execute", sh("echo ok", { file: "ix/nope.txt" })],
];
const { REPLACE_HANDLE_LINE } = await import(pathToFileURL(join(up, "src/core/contracts/constants.ts")).href);

// fresh makes a new DB root (tests/prd9-sandbox.test.mjs:114) and a ctx maker
// for it; code runs in the scratch project.
const fresh = () => {
  const root = mkdtempSync(join(tmpdir(), "cm-v2gen-"));
  const key = "1".repeat(16);
  mkdirSync(join(root, "projects", key), { recursive: true });
  const ctxFor = (sessionId) => ({
    project: { projectKey: key, projectDir: proj, dbPath: join(root, "projects", key, "context.db"), worktree: proj, containmentRoot: proj, agent: "claude-code", source: "env:CLAUDE_PROJECT_DIR" },
    sessionId,
    turn: 1,
    signal: new AbortController().signal,
  });
  return { root, ctxFor };
};
const storeSetup = async (id, setup, ctxFor) => {
  for (const e of setup) {
    const r = await tool("ctx_index").handler({ content: e.content, source: e.source }, ctxFor(e.session ?? "gen"));
    if (r.isError) throw new Error(id + ": setup failed: " + r.text);
  }
};

const cases = { tools: toolCases, search: searchCases, index: indexCases }[set];
if (set === "index") writeFixtures();
const results = [];
const byId = new Map();
for (const [id, name, rawInput, setupArg] of cases) {
  const input = typeof rawInput === "function" ? rawInput(byId) : rawInput;
  const { root, ctxFor } = fresh();
  const ctx = ctxFor("gen");
  let text, isError;
  if (name === "hook") {
    text = REPLACE_HANDLE_LINE(...input);
    isError = false;
  } else {
    if (set === "search") await storeSetup(id, setupArg ?? docs, ctxFor);
    const t = tool(name);
    const checked = checkCall(t, input);
    if (!checked.ok) {
      text = checked.line;
      isError = true;
    } else {
      const reply = await t.handler(checked.data, ctx);
      text = reply.text;
      isError = reply.isError;
    }
  }
  const pid = /pid (\d+)/.exec(text);
  if (id === "x-bg" && pid) {
    try { process.kill(-Number(pid[1]), "SIGKILL"); } catch { try { process.kill(Number(pid[1]), "SIGKILL"); } catch {} }
  }
  text = text.split(proj).join("<PROJ>").replace(/pid \d+/g, "pid <PID>");
  const result = { id, tool: name, input, text, isError };
  if (setupArg !== undefined) result.setup = setupArg;
  results.push(result);
  byId.set(id, result);
  rmSync(root, { recursive: true, force: true });
}

// Spec §4: the ordered read is a golden only where its pages join back to the
// stored text. Page through big from q-ordered-1, following each More: offset;
// each page is a head line, the text, then "\nMore: ..." when more is left.
if (set === "search") {
  const { root, ctxFor } = fresh();
  await storeSetup("ordered", bigSetup, ctxFor);
  const s = tool("ctx_search");
  let joined = "", offset = 0, pages = 0;
  for (;;) {
    const c = checkCall(s, { queries: [""], source: "big", offset });
    if (!c.ok) throw new Error("ordered read: " + c.line);
    const r = await s.handler(c.data, ctxFor("gen"));
    pages++;
    if (pages === 1 && r.text !== byId.get("q-ordered-1").text) throw new Error("ordered read: page 1 differs from q-ordered-1");
    if (pages === 2 && r.text !== byId.get("q-ordered-2").text) throw new Error("ordered read: page 2 differs from q-ordered-2");
    const body = r.text.slice(r.text.indexOf("\n") + 1);
    const next = moreOffset(r.text);
    joined += next === null ? body : body.slice(0, body.lastIndexOf("\nMore: "));
    if (next === null) break;
    offset = next;
  }
  rmSync(root, { recursive: true, force: true });
  if (joined !== big) {
    let i = 0;
    while (i < joined.length && joined[i] === big[i]) i++;
    console.error(`ordered read: ${pages} pages do not join back to the setup content: first difference at char ${i} (joined ${joined.length}, content ${big.length}): ${JSON.stringify(joined.slice(i - 20, i + 40))} vs ${JSON.stringify(big.slice(i - 20, i + 40))}`);
    process.exit(1);
  }
  console.log(`ordered read: ${pages} pages join back to the setup content`);
}

const doc = set === "index" ? { upstream: "v2.2.7", fixtures, cases: results } : { upstream: "v2.2.7", cases: results };
writeFileSync(out, JSON.stringify(doc, null, 2) + "\n");
console.log(`wrote ${results.length} cases to ${out}`);
