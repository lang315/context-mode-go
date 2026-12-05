#!/usr/bin/env node
// Golden parity generator for cmgo (spec §5.2). Run by hand, never by go test:
//
//   TS_REPO=/path/to/context-mode node tools/golden-gen/gen.mjs
//
// Reads testdata/corpus/ and writes testdata/golden/{chunks,sanitize,search,
// snippets,html}.json from the TS fork at $TS_REPO (commit a5e6dd31).
// Everything the TS code writes goes to a fresh temp dir: HOME and TMPDIR
// point there. The TS ctx_search MCP replies (tools.json) are no longer
// generated: v2-search.json (gen-v2.mjs) covers ctx_search now.
// Nothing is written to ~/.claude or $TS_REPO; start.mjs/postinstall never run.
import { spawnSync, execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const SELF = fileURLToPath(import.meta.url);
const ROOT = resolve(dirname(SELF), "../..");
const CORPUS = join(ROOT, "testdata/corpus");
const OUT = join(ROOT, "testdata/golden");
const TS_REPO = resolve(process.env.TS_REPO || "/Users/lang/GolandProjects/github.com/lang315/context-mode");
const TS_COMMIT = "a5e6dd31";

const writeJSON = (name, v) => writeFileSync(join(OUT, name), JSON.stringify(v, null, 2) + "\n");

// Corpus files in a fixed order; the Go tests index them in this same order.
function corpusFiles() {
  const kinds = { md: "markdown", logs: "plain", json: "json" };
  const files = [];
  for (const dir of Object.keys(kinds)) {
    for (const f of readdirSync(join(CORPUS, dir)).sort()) {
      files.push({ path: `${dir}/${f}`, kind: kinds[dir] });
    }
  }
  return files;
}

// ─────────────────────────────────────────────────────────
// Store phase (runs under tsx: imports $TS_REPO/src/store.ts)
// ─────────────────────────────────────────────────────────

// [id, query, opts]; opts: limit, source, contentType, mode ("like" | "exact").
const SEARCH_CASES = [
  ["q01", "connection pool"],
  ["q02", "max_connections"],
  ["q03", "idle_timeout connect_timeout"],
  ["q04", "rate limiter"],
  ["q05", "Retry-After"],
  ["q06", "heartbeat worker"],
  ["q07", "rollback deploy"],
  ["q08", "connections"],
  ["q09", "configuring"],
  ["q10", "Middlewa"],
  ["q11", "TestPoolTimeout"],
  ["q12", "nil pointer dereference"],
  ["q13", "upstream connection reset"],
  ["q14", "status=429"],
  ["q15", "café"],
  ["q16", "データベース"],
  ["q17", "😀"],
  ["q18", "Ada Lovelace"],
  ["q19", "admin"],
  ["q20", "src/pool"],
  ["q21", "the and of"],
  ["q22", "conection timout"],
  ["q23", "hearbeat"],
  ["q24", "authentcation"],
  ["q25", "zzzz qqqq"],
  ["q26", "quick brown fox"],
  ["q27", "sentinelword"],
  ["q28", "EXPLAIN ANALYZE"],
  ["q29", "pool", { source: "md/0" }],
  ["q30", "pool", { contentType: "code" }],
  ["q31", "connection", { limit: 5 }],
  ["q32", "connection", { source: "logs/sections.log", mode: "exact" }],
  ["q33", "ECONNREFUSED"],
  ["q34", "\"quoted phrase\" (parens) AND NOT pool"],
  ["q35", "a b"],
  ["q36", "webhook", { limit: 1 }],
];

const EXTRA_SANITIZE = [
  "", "   ", "foo:bar baz^2 ~fuzzy", "NEAR near Near", "Error error ERROR",
  "x y zz", "café's naïve", "path/to/file.go", "a-b_c d.e", "(nested (parens))",
];

const SNIPPET_MAXES = [200, 1500, 3000];

async function storePhase(tmp) {
  const { ContentStore, sanitizeQuery, sanitizeTrigramQuery } = await import(pathToFileURL(join(TS_REPO, "src/store.ts")).href);

  // extractSnippet lives in server.ts and is not reachable without starting
  // the server, so copy its source slice (positionsFromHighlight,
  // stripMarkers, extractSnippet) into a temp module.
  const server = readFileSync(join(TS_REPO, "src/server.ts"), "utf8");
  const start = server.indexOf('const STX = "\\x02";');
  const end = server.indexOf("export type BatchQueryScope");
  if (start < 0 || end < start) throw new Error("extractSnippet slice anchors not found in server.ts");
  const snippetFile = join(tmp, "snippet.ts");
  writeFileSync(snippetFile, server.slice(start, end));
  const { extractSnippet } = await import(pathToFileURL(snippetFile).href);

  const store = new ContentStore(join(tmp, "store.db"));
  const files = corpusFiles();
  const chunkFiles = [];
  for (const f of files) {
    const text = readFileSync(join(CORPUS, f.path), "utf8");
    const r = f.kind === "markdown" ? store.index({ content: text, source: f.path })
      : f.kind === "plain" ? store.indexPlainText(text, f.path)
      : store.indexJSON(text, f.path);
    const chunks = store.getChunksBySource(r.sourceId).map((c) => ({
      title: c.title, content: c.content, hasCode: c.contentType === "code",
    }));
    chunkFiles.push({ ...f, chunks, terms: store.getDistinctiveTerms(r.sourceId) });
  }
  writeJSON("chunks.json", { tsCommit: TS_COMMIT, files: chunkFiles });

  const sanitize = [];
  for (const q of [...SEARCH_CASES.map((c) => c[1]), ...EXTRA_SANITIZE]) {
    sanitize.push({ in: q, porter: sanitizeQuery(q, "OR"), trigram: sanitizeTrigramQuery(q, "OR") });
  }
  writeJSON("sanitize.json", { tsCommit: TS_COMMIT, cases: sanitize });

  const cases = [];
  const snippets = [];
  for (const [id, query, o = {}] of SEARCH_CASES) {
    const limit = o.limit ?? 3;
    const rs = store.searchWithFallback(query, limit, o.source, o.contentType, o.mode ?? "like");
    cases.push({
      id, query, limit, source: o.source ?? "", contentType: o.contentType ?? "", mode: o.mode ?? "like",
      results: rs.map((r) => ({ key: `${r.source}::${r.title}`, contentType: r.contentType, highlighted: r.highlighted ?? "" })),
    });
    rs.forEach((r, i) => {
      const s = {};
      for (const max of SNIPPET_MAXES) s[max] = extractSnippet(r.content, query, max, r.highlighted);
      snippets.push({ id: `${id}#${i}`, query, content: r.content, highlighted: r.highlighted ?? "", snippets: s });
    });
  }
  writeJSON("search.json", { tsCommit: TS_COMMIT, files, cases });
  writeJSON("snippets.json", { tsCommit: TS_COMMIT, cases: snippets });
  store.close();
}

// ─────────────────────────────────────────────────────────
// HTML phase: Turndown with the options of buildFetchCode (S:3098-3101)
// ─────────────────────────────────────────────────────────

function htmlPhase() {
  const require = createRequire(join(TS_REPO, "package.json"));
  const TurndownService = require("turndown");
  const { gfm } = require("turndown-plugin-gfm");
  const cases = [];
  for (const f of readdirSync(join(CORPUS, "html")).sort()) {
    const td = new TurndownService({ headingStyle: "atx", codeBlockStyle: "fenced" });
    td.use(gfm);
    td.remove(["script", "style", "nav", "header", "footer", "noscript"]);
    cases.push({ path: `html/${f}`, markdown: td.turndown(readFileSync(join(CORPUS, "html", f), "utf8")) });
  }
  writeJSON("html.json", { tsCommit: TS_COMMIT, cases });
}

// ─────────────────────────────────────────────────────────

async function main() {
  const phase = process.argv.find((a) => a.startsWith("--phase="))?.slice(8);
  if (phase === "store") return storePhase(process.argv[process.argv.length - 1]);

  const head = execFileSync("git", ["-C", TS_REPO, "rev-parse", "HEAD"], { encoding: "utf8" }).trim();
  if (!head.startsWith(TS_COMMIT)) throw new Error(`TS_REPO is at ${head}, want ${TS_COMMIT}`);
  mkdirSync(OUT, { recursive: true });
  const tmp = mkdtempSync(join(tmpdir(), "cmgo-golden-"));
  try {
    const env = { ...process.env, HOME: tmp, TMPDIR: tmp };
    const r = spawnSync(join(TS_REPO, "node_modules/.bin/tsx"), [SELF, "--phase=store", tmp], { env, stdio: "inherit" });
    if (r.status !== 0) throw new Error(`store phase failed (status ${r.status})`);
    htmlPhase();
  } finally {
    rmSync(tmp, { recursive: true, force: true });
  }
  console.log(`golden files written to ${OUT}`);
}

main().catch((e) => { console.error(e); process.exit(1); });
