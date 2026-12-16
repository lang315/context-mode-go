#!/usr/bin/env node
// Golden parity generator for cmgo (spec §5.2). Run by hand, never by go test:
//
//   TS_REPO=/path/to/context-mode node tools/golden-gen/gen.mjs
//
// Reads testdata/corpus/ and writes testdata/golden/{chunks,html}.json from the TS fork at $TS_REPO (commit a5e6dd31).
// Everything the TS code writes goes to a fresh temp dir: HOME and TMPDIR
// point there. The TS ctx_search MCP replies (tools.json) are no longer
// generated, and neither are the search, snippet and sanitize goldens (PR 6b):
// v2-search.json and v2-ranking.json (gen-v2.mjs) cover them.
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

async function storePhase(tmp) {
  const { ContentStore } = await import(pathToFileURL(join(TS_REPO, "src/store.ts")).href);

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
