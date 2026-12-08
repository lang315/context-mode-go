#!/usr/bin/env python3
"""Net effect of cmgo on re-sent context: bytes it keeps out vs bytes it injects.
Read-only on ~/.claude; output is numbers only (no transcript text is printed or stored).

    python3 -I net_audit.py [--since 2026-12-06T05:49:00] [--until NOW] [--self-test]

Method (tools/audit/METHOD.md, "Net re-sent context"):
 1. A transcript is cut into segments at compact_boundary system lines. Every assistant API
    request (deduped by requestId, else message.id) re-sends all earlier items of its segment.
 2. Re-send factor of an item = requests of its segment, inside the period, that start after it.
 3. Input tokens = input + cache_read + cache_creation of each deduped request; 4 bytes = 1 token.
 4. SAVED = bytes not sent, times factor:
      bash: a Bash tool_result that is a cmgo replacement (original size - result size, max 30000,
            0 when the replacement names a persisted Claude Code file);
      ctx_*: tool_stats.bytes_kept of (tool, window=session id), spread evenly over that
            session's calls of the tool found in its transcripts (main and subagents).
    INJECTED = bytes cmgo adds, times factor: cmgo-hook SessionStart additionalContext (routing
    block vs session memory), cmgo-hook PreToolUse additionalContext tips, and the routing block
    at the head of each subagent prompt (re-sent over that subagent's own requests).
    ctx_* results are not injected (they replace what the model would have read).
 5. Items count when their own timestamp is in [since, until); so do requests. An item from before
    `since` is not counted, even if later requests of the period re-send it.
"""
import argparse, collections, datetime, glob, json, os, re, shutil, sqlite3, sys, tempfile, time

sys.dont_write_bytecode = True  # no __pycache__ in the repo

HOME = os.path.expanduser("~")
ROOT = os.path.join(HOME, ".claude", "projects")
DB = os.path.join(HOME, ".claude", "cmgo", "cmgo.db")
TEST_MARKS = ("scratchpad", "e2e", "mem-observer", "private-tmp", "/private/tmp")
TOOL_ALIASES = {"ctx_batch_execute": "ctx_batch", "ctx_fetch_and_index": "ctx_index", "ctx_execute_file": "ctx_execute"}
BASH_MAX = 30000  # compact.MaxBytes: the hook records kept = min(original - replacement, 30000)
BASH_RE = re.compile(r"\[cmgo: ([\d.]+) KB, \d+ lines; the middle is kept out of context\.")
SIZE_RE = re.compile(r"\}\) \((\d+) B\); queries:")  # v2 handle line: exact original size
BLOCK_START, BLOCK_END = "<context_window_protection>", "</context_window_protection>"
SHORT_LINE = "cmgo: for large output use "  # SessionStart line since 2026-12-06
SAVED = ("bash", "ctx_execute", "ctx_batch", "ctx_index", "ctx_other")
INJECTED = ("sessionstart_routing", "sessionstart_memory", "subagent_block", "pretooluse_tips", "other_hooks")


def text_of(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return "".join(x.get("text", "") for x in content if isinstance(x, dict))
    return ""


def bash_saved(text):
    """Bytes a cmgo Bash replacement kept out of context, or None when text is not one."""
    if "[cmgo: " not in text:
        return None
    m = BASH_RE.search(text)
    if not m or not ("indexed as" in text or SIZE_RE.search(text)):
        return None
    if "The whole output is also in" in text:
        return 0  # persisted by Claude Code: the hook records kept=0
    s = SIZE_RE.search(text)
    orig = int(s.group(1)) if s else round(float(m.group(1)) * 1024)
    return max(0, min(orig - len(text.encode()), BASH_MAX))


def split_start(ac):
    """(routing, memory) bytes of a cmgo SessionStart additionalContext."""
    n, routing = len(ac.encode()), 0
    i = ac.find(BLOCK_START)
    j = ac.find(BLOCK_END, i + 1) if i >= 0 else -1
    if j >= 0:
        routing += len(ac[i:j + len(BLOCK_END)].encode())
    if ac.startswith(SHORT_LINE):
        routing += len(ac.split("\n", 1)[0].encode())
    return routing, n - routing


class Acc:
    """Sums of one run. parts[name] = [resent_bytes, onetime_bytes, items]."""

    def __init__(self):
        self.parts = collections.defaultdict(lambda: [0, 0, 0])
        self.requests = self.tokens = 0
        self.files = collections.Counter()
        self.calls = collections.Counter()      # (tool, window) -> ctx tool_use in transcripts, all time
        self.ctx_items = collections.defaultdict(lambda: [0, 0])  # (tool, window) -> [in-period items, their factors]

    def add(self, part, nbytes, factor, once=True):
        p = self.parts[part]
        p[0] += nbytes * factor
        p[1] += nbytes if once else 0
        p[2] += 1


def scan_lines(lines, acc, since, until, window, is_sub, cmgo_tool_prefix="mcp__cmgo__"):
    """Add one transcript's numbers to acc. window = session id (for the DB join)."""
    inp = lambda ts: since <= ts < until
    reqs = {}                       # request key -> [ts, tokens]
    seg_n = seg_items = None
    items = []                      # (part, bytes, key, seen_at_item) of the open segment
    bash_ids, ctx_ids, seen_calls = set(), set(), set()
    first_user = is_sub

    def close():
        for part, nbytes, key, at in items:
            factor = seg_n - at
            if key is not None:
                acc.ctx_items[key][0] += 1
                acc.ctx_items[key][1] += factor
            else:
                acc.add(part, nbytes, factor)
        items.clear()

    seg_n = 0
    for line in lines:
        has_usage = '"usage"' in line and '"assistant"' in line
        boundary = "compact_boundary" in line
        hook = '"hook_success"' in line and "cmgo-hook" in line
        tool_use = '"tool_use"' in line
        result = '"tool_result"' in line and "[cmgo: " in line
        if not (has_usage or boundary or hook or tool_use or result or first_user):
            continue
        try:
            o = json.loads(line)
        except ValueError:
            continue
        t = o.get("type")
        if t == "api-request-blob":
            continue
        ts = o.get("timestamp") or ""
        if boundary and t == "system" and o.get("subtype") == "compact_boundary":
            close()
            seg_n = 0
            continue
        m = o.get("message") if isinstance(o.get("message"), dict) else {}
        if first_user and t == "user":
            first_user = False
            txt = text_of(m.get("content"))
            i = txt.find(BLOCK_START)
            j = txt.find(BLOCK_END, i + 1) if i >= 0 else -1
            if j >= 0 and inp(ts):
                blk = txt[i:j + len(BLOCK_END)]
                if cmgo_tool_prefix in blk:
                    items.append(("subagent_block", len(blk.encode()), None, 0))
        a = o.get("attachment")
        if hook and isinstance(a, dict) and a.get("type") == "hook_success" and "cmgo-hook" in a.get("command", "") and inp(ts):
            try:
                ac = json.loads(a.get("stdout") or "")["hookSpecificOutput"].get("additionalContext")
            except (ValueError, KeyError, TypeError, AttributeError):
                ac = None
            name = a.get("hookName", "")
            if isinstance(ac, str) and ac:
                if name.startswith("SessionStart"):
                    r, mem = split_start(ac)
                    items.append(("sessionstart_routing", r, None, seg_n))
                    items.append(("sessionstart_memory", mem, None, seg_n))
                elif name.startswith("PreToolUse"):
                    items.append(("pretooluse_tips", len(ac.encode()), None, seg_n))
                else:
                    items.append(("other_hooks", len(ac.encode()), None, seg_n))
        if t == "assistant" and has_usage:
            u = m.get("usage") if isinstance(m.get("usage"), dict) else {}
            tok = (u.get("input_tokens") or 0) + (u.get("cache_read_input_tokens") or 0) + (u.get("cache_creation_input_tokens") or 0)
            rid = o.get("requestId") or m.get("id")
            if rid in reqs:
                reqs[rid][1] = max(reqs[rid][1], tok)
            elif rid:
                reqs[rid] = [ts, tok]
                seg_n += inp(ts)  # only requests of the period re-send
        c = m.get("content")
        if not isinstance(c, list):
            continue
        for x in c:
            if not isinstance(x, dict):
                continue
            if x.get("type") == "tool_use":
                name, tid = x.get("name", ""), x.get("id")
                if name == "Bash":
                    bash_ids.add(tid)
                elif name.startswith(cmgo_tool_prefix + "ctx_") and tid not in seen_calls:
                    seen_calls.add(tid)
                    tool = name[len(cmgo_tool_prefix):]
                    tool = TOOL_ALIASES.get(tool, tool)
                    acc.calls[(tool, window)] += 1
                    if inp(ts):
                        items.append(("ctx", 0, (tool, window), seg_n))
            elif x.get("type") == "tool_result" and x.get("tool_use_id") in bash_ids and inp(ts):
                n = bash_saved(text_of(x.get("content")))
                if n is not None:
                    items.append(("bash", n, None, seg_n))
    close()
    for ts, tok in reqs.values():
        if inp(ts):
            acc.requests += 1
            acc.tokens += tok


def scan_tree(acc, since, until, root=ROOT):
    cutoff = datetime.datetime.fromisoformat(since).replace(tzinfo=datetime.timezone.utc).timestamp()
    paths = glob.glob(os.path.join(root, "*", "*.jsonl")) + glob.glob(os.path.join(root, "*", "*", "subagents", "agent-*.jsonl"))
    for p in sorted(paths):
        rel = os.path.relpath(p, root).split(os.sep)
        if any(k in rel[0] for k in TEST_MARKS) or os.stat(p).st_mtime < cutoff:
            continue
        sub = "subagents" in rel
        window = rel[1] if sub else os.path.splitext(rel[1])[0]
        acc.files["sub" if sub else "main"] += 1
        with open(p, errors="replace") as fh:
            scan_lines(fh, acc, since, until, window, sub)


def read_db(path, before=None):
    """{(tool, window): (calls, bytes_kept)} from a private copy of the cmgo DB."""
    tmp = tempfile.mkdtemp(prefix="cmgo-net-audit-")
    try:
        cp = os.path.join(tmp, "c.db")
        try:
            src = sqlite3.connect("file:" + path + "?mode=ro", uri=True)
            dst = sqlite3.connect(cp)
            src.backup(dst)
            src.close()
            dst.close()
        except sqlite3.Error:  # read-only WAL open refused: copy the files, as the other audits do
            shutil.copy(path, cp)
            if os.path.exists(path + "-wal"):
                shutil.copy(path + "-wal", cp + "-wal")
        c = sqlite3.connect(cp)
        rows = c.execute("SELECT tool, window, sum(calls), sum(bytes_kept) FROM tool_stats WHERE updated_at < ? GROUP BY tool, window",
                         (before or "9999",)).fetchall()
        c.close()
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
    return {(TOOL_ALIASES.get(t, t), w): (n, k) for t, w, n, k in rows}


def resolve_ctx(acc, db):
    """Turn per-(tool, window) item counts into bytes; return diagnostics."""
    diag = collections.Counter()
    for (tool, window), (n_items, factors) in acc.ctx_items.items():
        calls, kept = db.get((tool, window), (0, 0))
        found = acc.calls[(tool, window)]
        if not kept or not found:
            continue
        per = kept / found
        part = tool if tool in SAVED else "ctx_other"
        p = acc.parts[part]
        p[0] += per * factors
        p[1] += per * n_items
        p[2] += n_items
    for (tool, window), (calls, kept) in db.items():
        if tool.startswith("ctx_"):
            diag["db_calls"] += calls
            diag["db_kept"] += kept
            f = acc.calls[(tool, window)]
            diag["found_calls"] += min(f, calls)
            if f:
                diag["matched_kept"] += kept
    diag["transcript_ctx_calls"] = sum(acc.calls.values())
    return diag


def report(acc, diag, since, until, out=print):
    mb = lambda b: "%9.1f MB" % (b / 1e6)
    tok = max(1, acc.tokens)
    out("period %s .. %s (UTC, end exclusive)" % (since, until))
    out("transcripts read: %d main, %d subagent" % (acc.files["main"], acc.files["sub"]))
    out("requests %d, input tokens %.3f B" % (acc.requests, acc.tokens / 1e9))
    rows = []
    for title, names, sign in (("SAVED re-sent", SAVED, 1), ("INJECTED re-sent", INJECTED, -1)):
        out(title)
        tot = 0
        for n in names:
            p = acc.parts.get(n, [0, 0, 0])
            tot += p[0]
            out("  %-22s %s  %6.2f%% of input  (%d items)" % (n, mb(p[0]), 100 * p[0] / 4 / tok, p[2]))
        out("  %-22s %s  %6.2f%% of input" % ("total", mb(tot), 100 * tot / 4 / tok))
        rows.append(tot)
    net = rows[0] - rows[1]
    out("NET (saved - injected) re-sent %.2f MB = %.2f M tokens = %.3f%% of input" % (net / 1e6, net / 4 / 1e6, 100 * net / 4 / tok))
    routing = sum(acc.parts.get(n, [0])[0] for n in ("sessionstart_routing", "subagent_block", "pretooluse_tips"))
    out("  routing cost (SessionStart block + subagent block + PreToolUse tips) %s; session memory %s"
        % (mb(routing).strip(), mb(acc.parts.get("sessionstart_memory", [0])[0]).strip()))
    s1 = sum(acc.parts.get(n, [0, 0])[1] for n in SAVED)
    i1 = sum(acc.parts.get(n, [0, 0])[1] for n in INJECTED)
    out("one-time (factor 1): saved %s, injected %s, net %s" % (mb(s1).strip(), mb(i1).strip(), mb(s1 - i1).strip()))
    if diag:
        out("ctx join: DB %d calls / %.1f MB kept; matched in transcripts %d calls, kept of matched windows %.1f MB; transcript ctx calls %d"
            % (diag["db_calls"], diag["db_kept"] / 1e6, diag["found_calls"], diag["matched_kept"] / 1e6, diag["transcript_ctx_calls"]))


def self_test():
    S, U = "2026-12-01T00:00:00", "2026-12-02T00:00:00"
    big = "A" * 6000
    repl = 'head\n\n[cmgo: 5.9 KB, 120 lines; the middle is kept out of context.]\n...\ntail\n\nctx_search({queries:["x"], source:"s1"}) (6000 B); queries:[""] is in order.'
    start_ac = "<context_window_protection>" + "r" * 100 + "</context_window_protection>\n<session_knowledge>" + "m" * 50 + "</session_knowledge>"
    hook = {"type": "attachment", "timestamp": "2026-12-01T00:00:01Z", "attachment": {"type": "hook_success", "hookName": "SessionStart:startup",
            "command": "/x/cmgo-hook sessionstart", "stdout": json.dumps({"hookSpecificOutput": {"additionalContext": start_ac}})}}

    def asst(rid, ts, tok, blocks=()):
        return {"type": "assistant", "requestId": rid, "timestamp": ts, "message": {"id": "m" + rid, "content": list(blocks),
                "usage": {"input_tokens": tok, "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0}}}

    tu = lambda i, n: {"type": "tool_use", "id": i, "name": n, "input": {}}
    tr = lambda i, t: {"type": "tool_result", "tool_use_id": i, "content": t}
    t = [
        hook,                                                                           # segment 1: injected before 3 requests
        asst("r1", "2026-12-01T00:00:02Z", 100, [tu("b1", "Bash")]),
        asst("r1", "2026-12-01T00:00:02Z", 100, [tu("c1", "mcp__cmgo__ctx_execute")]),  # same request again: deduped
        {"type": "user", "timestamp": "2026-12-01T00:00:03Z", "message": {"content": [tr("b1", repl), tr("c1", "ok")]}},
        asst("r2", "2026-12-01T00:00:04Z", 200),
        asst("r3", "2026-12-01T00:00:05Z", 300),
        {"type": "system", "subtype": "compact_boundary", "timestamp": "2026-12-01T00:00:06Z"},
        {"type": "attachment", "timestamp": "2026-12-01T00:00:06.5Z", "attachment": {"type": "hook_success", "hookName": "PreToolUse:Bash",
         "command": "/x/cmgo-hook pretooluse", "stdout": json.dumps({"hookSpecificOutput": {"additionalContext": "tip!"}})}},
        asst("r4", "2026-12-01T00:00:07Z", 400),                                         # segment 2: one request in the period
        asst("r5", "2026-12-02T00:00:08Z", 999),                                         # at `until`: not counted
    ]
    acc = Acc()
    scan_lines((json.dumps(x) for x in t), acc, S, U, "sess1", False)
    db = {("ctx_execute", "sess1"): (1, 5000), ("ctx_execute", "other"): (3, 9)}
    diag = resolve_ctx(acc, db)
    # factors: the hook sits before r1..r3 (3); the Bash result and the ctx call sit after r1 (2)
    routing, mem = split_start(start_ac)
    assert (routing, mem) == (len("<context_window_protection>") + 100 + len("</context_window_protection>"), len(start_ac) - routing)
    assert acc.requests == 4 and acc.tokens == 1000, (acc.requests, acc.tokens)
    saved_bash = 6000 - len(repl.encode())
    assert bash_saved(repl) == saved_bash and bash_saved("plain output") is None
    assert acc.parts["bash"][:2] == [saved_bash * 2, saved_bash], acc.parts["bash"]
    assert acc.parts["sessionstart_routing"][:2] == [routing * 3, routing], acc.parts["sessionstart_routing"]
    assert acc.parts["sessionstart_memory"][:2] == [mem * 3, mem], acc.parts["sessionstart_memory"]
    assert acc.parts["pretooluse_tips"][:2] == [4, 4], acc.parts["pretooluse_tips"]  # r5 is outside the period: factor 1
    assert acc.parts["ctx_execute"][:2] == [5000 * 2, 5000], acc.parts["ctx_execute"]
    assert diag["db_calls"] == 4 and diag["found_calls"] == 1
    assert bash_saved("[cmgo: 40.0 KB, 9 lines; the middle is kept out of context.] [cmgo: the full output is indexed as \"b\". The whole output is also in \"/x\"") == 0
    # a subagent: the routing block in its first prompt is re-sent by each of its own requests
    blk = BLOCK_START + "mcp__cmgo__ctx_execute" + BLOCK_END
    sub = Acc()
    scan_lines((json.dumps(x) for x in [
        {"type": "user", "timestamp": "2026-12-01T01:00:00Z", "message": {"content": "task " + blk}},
        asst("s1", "2026-12-01T01:00:01Z", 10), asst("s2", "2026-12-01T01:00:02Z", 10)]), sub, S, U, "sess1", True)
    assert sub.parts["subagent_block"][:2] == [len(blk) * 2, len(blk)], sub.parts["subagent_block"]
    print("self-test ok")


def main():
    now = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S")
    ap = argparse.ArgumentParser()
    ap.add_argument("--since", default="2026-12-06T05:49:00")
    ap.add_argument("--until", default=now)
    ap.add_argument("--rows-before", help="only tool_stats rows updated before this UTC time (a DB as it was then)")
    ap.add_argument("--self-test", action="store_true")
    a = ap.parse_args()
    if a.self_test:
        return self_test()
    since, until = (datetime.datetime.fromisoformat(x.rstrip("Z")).strftime("%Y-%m-%dT%H:%M:%S") for x in (a.since, a.until))
    t0 = time.time()
    acc = Acc()
    scan_tree(acc, since, until)
    diag = resolve_ctx(acc, read_db(DB, a.rows_before and a.rows_before.replace('T', ' ')))
    report(acc, diag, since, until)
    print("runtime %.0f s" % (time.time() - t0))


if __name__ == "__main__":
    sys.exit(main())
