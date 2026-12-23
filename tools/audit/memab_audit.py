#!/usr/bin/env python3
"""Session memory resume proxies: what the model does right after an auto compaction.
Read-only on ~/.claude (transcripts only; no DB). Output is numbers only: no transcript text is printed or stored.

    python3 -I memab_audit.py [--since ISO] [--until ISO] [--out DIR] [--self-test]
    python3 -I memab_audit.py --a FROM..TO --b FROM..TO [--out DIR]     # two windows side by side

Recovered from the scratch script memab.py of 2026-11-08 (Write + one patch in the transcripts of that
session); definitions are in METHOD.md, "Session memory resume proxies". A compaction belongs to a
window by the timestamp of its compact_boundary line, FROM <= ts < TO. The report goes to stdout and
to <out>/memab.md (default ~/.cache/cmgo-audit, or $CMGO_AUDIT_OUT).
"""
import argparse, collections, glob, json, os, re, statistics, sys

sys.dont_write_bytecode = True  # no __pycache__ in the repo

HOME = os.path.expanduser("~")
ROOT = os.path.join(HOME, ".claude", "projects")
DEFAULT_OUT = os.environ.get("CMGO_AUDIT_OUT") or os.path.join(HOME, ".cache", "cmgo-audit")
CUT = "2026-11-03T23:17"  # 2026-11-04 06:17 +07, install of 15a6944 (spilled contexts stop)
EDIT = {"Edit", "Write", "MultiEdit", "NotebookEdit"}
WORD = re.compile(r"\w+", re.U)
ORIENT = re.compile(r"\s*(cd \S+ && )?(git (status|log|diff|show)|ls|cat|head|sed -n)\b")
GROUPS = ("without (spilled)", "with, before", "with, after")
SPILL = 10000  # Claude Code's hook additionalContext limit, in JS string length


def jslen(s):
    return len(s.encode("utf-16-le")) // 2


def human(o):
    """The text of a prompt the user typed, else None."""
    if o.get("type") != "user" or o.get("isMeta") or o.get("isCompactSummary") or o.get("isSidechain"):
        return None
    c = (o.get("message") or {}).get("content")
    if isinstance(c, list):
        if any(isinstance(x, dict) and x.get("type") == "tool_result" for x in c):
            return None
        c = " ".join(x.get("text", "") for x in c if isinstance(x, dict))
    if not isinstance(c, str) or not c.strip():
        return None
    s = c.strip()
    if s.startswith(("<", "[Request interrupted", "Caveat:", "This session is being continued")):
        return None
    return s


def similar(a, b):
    wa, wb = set(WORD.findall(a.lower())), set(WORD.findall(b.lower()))
    if len(wa) < 3 or len(wb) < 3:
        return False
    return len(wa & wb) / len(wa | wb) >= 0.5


def scan(lines):
    """One record per compaction that cmgo's SessionStart:compact hook saw (group is None otherwise and the record is dropped)."""
    recs, cur, last_prompt = [], None, None
    seen_files = set()

    def close():
        if cur and cur["group"]:
            recs.append(cur)

    for l in lines:
        try:
            o = json.loads(l)
        except ValueError:
            continue
        t = o.get("type")
        if t == "system" and o.get("subtype") == "compact_boundary":
            close()
            meta = o.get("compactMetadata") or {}
            cur = dict(ts=o.get("timestamp", ""), trigger=meta.get("trigger"), group=None, last=last_prompt,
                       tools=0, reqs=set(), before_edit=None, asked=False, continued=False, lookup=False,
                       repeat=False, done=False, reread=0, orient=0, first=0)
            continue
        if t == "assistant" and not o.get("isSidechain"):
            for x in (o.get("message") or {}).get("content") or []:
                if isinstance(x, dict) and x.get("type") == "tool_use" and x.get("name") == "Read" and (cur is None or cur["done"]):
                    inp = x.get("input")
                    seen_files.add(inp.get("file_path") if isinstance(inp, dict) else None)
        if cur is None or cur["done"]:
            h = human(o)
            if h:
                last_prompt = h
            continue
        a = o.get("attachment")
        if isinstance(a, dict) and a.get("type") == "hook_success" and a.get("hookName") == "SessionStart:compact" and isinstance(a.get("command"), str) and "cmgo-hook" in a["command"]:
            try:
                out = json.loads(a.get("stdout") or "{}")
            except (ValueError, TypeError):
                out = None
            hso = out.get("hookSpecificOutput") if isinstance(out, dict) else None
            ctx = hso.get("additionalContext", "") if isinstance(hso, dict) else ""
            if isinstance(ctx, str) and ("<session_knowledge" in ctx or "<context_mode_state" in ctx):  # TS-era block, v2 state block (#25)
                cur["group"] = GROUPS[0] if jslen(ctx) > SPILL else (GROUPS[1] if cur["ts"] < CUT else GROUPS[2])
            continue
        h = human(o)
        if h:  # the segment ends at the user's next prompt
            cur["repeat"] = bool(cur["last"]) and similar(h, cur["last"])
            cur["done"] = True
            last_prompt = h
            continue
        if t != "assistant" or o.get("isSidechain"):
            continue
        m = o.get("message") or {}
        cur["reqs"].add(o.get("requestId") or m.get("id"))
        c = m.get("content") or []
        uses = [x for x in c if isinstance(x, dict) and x.get("type") == "tool_use"]
        for x in uses:
            cur["continued"] = True
            n = x.get("name")
            if not isinstance(n, str):
                n = ""
            inp = x.get("input")
            if not isinstance(inp, dict):
                inp = {}
            cmd = inp.get("command")
            cmd = cmd if isinstance(cmd, str) else ""
            if n.endswith("ctx_search") and (inp.get("source") == "session-events" or inp.get("sort") == "timeline"):
                cur["lookup"] = True
            if cur["before_edit"] is None and (n in EDIT or (n == "Bash" and "git commit" in cmd)):
                cur["before_edit"] = cur["tools"]
            if cur["tools"] < 30:
                cur["first"] += 1
                if n == "Read" and inp.get("file_path") in seen_files:
                    cur["reread"] += 1
                if n == "Bash" and ORIENT.match(cmd):
                    cur["orient"] += 1
            if n == "Read":
                seen_files.add(inp.get("file_path"))
            cur["tools"] += 1
        txt = "".join(x.get("text", "") for x in c if isinstance(x, dict) and x.get("type") == "text").strip()
        if not uses and txt and m.get("stop_reason") == "end_turn":
            cur["asked"] = txt.rstrip("*_ `").endswith("?")
    close()
    return recs


def wilson(k, n):
    z, p = 1.96, k / n
    d = 1 + z * z / n
    c = (p + z * z / (2 * n)) / d
    h = z * ((p * (1 - p) / n + z * z / (4 * n * n)) ** 0.5) / d
    return (100 * (c - h), 100 * (c + h))


def rate(rs, key):
    k = sum(1 for r in rs if r[key])
    lo, hi = wilson(k, len(rs))
    return "%d/%d = %.0f%% (CI %.0f-%.0f)" % (k, len(rs), 100.0 * k / len(rs), lo, hi)


def summ(rs):
    """(label, text) rows of every proxy for the records rs (not empty), in print order."""
    rows = [("resumed work by itself", rate(rs, "continued")),
            ("turn ended with a question to the user", rate(rs, "asked")),
            ("next prompt repeats the last request", rate(rs, "repeat")),
            ("searched session memory", rate(rs, "lookup"))]
    be = [r["before_edit"] for r in rs if r["before_edit"] is not None]
    rows.append(("tool calls before the first edit", "median %s (n=%d with an edit)" % (statistics.median(be) if be else "-", len(be))))
    for key, label in (("reread", "re-reads of files read before (first 30)"), ("orient", "git status/log/diff, ls, cat (first 30)")):
        v = [r[key] for r in rs if r["first"]]
        rows.append((label, "mean %.2f, median %s (n=%d)" % (statistics.mean(v), statistics.median(v), len(v)) if v else "- (n=0)"))
    rows.append(("requests until the next prompt", "median %s" % statistics.median(len(r["reqs"]) for r in rs)))
    return rows


def in_window(recs, lo, hi):
    return [r for r in recs if (not lo or r["ts"] >= lo) and (not hi or r["ts"] < hi) and r["trigger"] == "auto"]


def single(recs, lo, hi):
    out = ["Window %s .. %s, auto compactions (compact_boundary timestamp)." % (lo or "start", hi or "now")]
    inw = in_window(recs, lo, hi)
    out.append("Compactions seen by cmgo, all triggers: %s" % sorted(collections.Counter(
        (r["trigger"], r["group"]) for r in recs if (not lo or r["ts"] >= lo) and (not hi or r["ts"] < hi)).items()))
    for name in GROUPS:
        rs = [r for r in inw if r["group"] == name]
        if not rs:
            out.append("== %s: n=0" % name)
            continue
        out.append("== %s: n=%d" % (name, len(rs)))
        out += ["  %-42s %s" % row for row in summ(rs)]
    return out


def compare(recs, wa, wb):
    ra, rb = in_window(recs, *wa), in_window(recs, *wb)
    out = ["| proxy | A %s..%s | B %s..%s |" % (wa + wb), "|---|---|---|"]
    out.append("| auto compactions (n) | %d | %d |" % (len(ra), len(rb)))
    out.append("| by group | %s | %s |" % tuple(", ".join("%s %d" % (g, sum(1 for r in x if r["group"] == g)) for g in GROUPS) for x in (ra, rb)))
    if ra and rb:
        for (label, a), (_, b) in zip(summ(ra), summ(rb)):
            out.append("| %s | %s | %s |" % (label, a, b))
    return out


def window(s):
    lo, sep, hi = s.partition("..")
    if not sep:
        raise argparse.ArgumentTypeError("expected FROM..TO, got %r" % s)
    return tuple(x.rstrip("Z") for x in (lo, hi))


def self_test():
    def ev(*xs):
        return [json.dumps(x) for x in xs]

    def use(rid, name, **inp):
        return {"type": "assistant", "requestId": rid, "message": {"content": [{"type": "tool_use", "name": name, "input": inp}]}}

    def boundary(ts, trigger="auto"):
        return {"type": "system", "subtype": "compact_boundary", "timestamp": ts, "compactMetadata": {"trigger": trigger}}

    def hook(n, tag="<session_knowledge>"):
        return {"type": "attachment", "attachment": {"type": "hook_success", "hookName": "SessionStart:compact", "command": "cmgo-hook sessionstart",
                                                     "stdout": json.dumps({"hookSpecificOutput": {"additionalContext": tag + "x" * n}})}}

    summary = {"type": "user", "isCompactSummary": True, "message": {"content": "This session is being continued"}}
    L = [
        {"type": "user", "message": {"content": "fix the login bug in auth"}},
        use("r0", "Read", file_path="/a"),
        boundary("2026-10-30"), summary, hook(10001),
        use("r1", "Read", file_path="/a"),
        use("r2", "Bash", command="git status"),
        use("r3", "Edit"),
        {"type": "assistant", "requestId": "r4", "message": {"stop_reason": "end_turn", "content": [{"type": "text", "text": "Done. Merge now?"}]}},
        {"type": "user", "message": {"content": "please fix the login bug in auth"}},
        use("r5", "Edit"),
    ]
    (r,) = scan(ev(*L))
    got = (r["group"], r["continued"], r["before_edit"], r["asked"], r["repeat"], r["reread"], r["orient"], len(r["reqs"]), r["lookup"])
    assert got == ("without (spilled)", True, 2, True, True, 1, 1, 4, False), got

    # contexts of exactly 10,000 chars (not spilled) before/after the cut, 10,001 (spilled); a manual one; a lookup; a Bash commit as the first edit
    M = [
        boundary("2026-11-03T10:00"), summary, hook(9981),
        use("a1", "mcp__cmgo__ctx_search", sort="timeline"), use("a2", "Bash", command="git commit -m x"),
        {"type": "user", "message": {"content": "thanks"}},
        boundary("2026-11-05T10:00"), summary, hook(9981), {"type": "user", "message": {"content": "go on"}},
        boundary("2026-11-06T10:00", "manual"), summary, hook(9982), use("b1", "Read", file_path="/z"),
        boundary("2026-11-07T10:00"), summary,  # no cmgo hook: dropped
    ]
    recs = scan(ev(*M))
    assert [(x["group"], x["trigger"]) for x in recs] == [("with, before", "auto"), ("with, after", "auto"), ("without (spilled)", "manual")], recs
    assert recs[0]["lookup"] and recs[0]["before_edit"] == 1 and not recs[1]["continued"]
    assert len(in_window(recs, "2026-11-04", None)) == 1 and len(in_window(recs, None, "2026-11-04")) == 1
    assert len(in_window(recs, "2026-11-03T10:00", "2026-11-05T10:00")) == 1  # FROM <= ts < TO
    assert window("2026-12-01..2026-12-15T09:00Z") == ("2026-12-01", "2026-12-15T09:00")
    lo, hi = wilson(0, 10)
    assert abs(lo) < 1e-9 and 25 < hi < 30, (lo, hi)
    assert compare(recs, ("2026-11-03", "2026-11-04"), ("2026-11-05", "2026-11-06"))[0].startswith("| proxy")

    # the v2 state block counts like the TS-era one; a context with neither block is not a record
    V = [
        boundary("2026-12-16T10:00"), summary, hook(100, '<context_mode_state session="s" upto="1">'), use("v1", "Edit"),
        boundary("2026-12-17T10:00"), summary, hook(100, "cmgo: no block"), use("v2", "Edit"),
    ]
    assert [(x["group"], x["ts"]) for x in scan(ev(*V))] == [("with, after", "2026-12-16T10:00")]

    # a hook with no command, a stdout that is not an object, a Bash call with no command: skipped, no crash
    N = [
        {"type": "assistant", "requestId": "n0", "message": {"content": [{"type": "tool_use", "name": "Read", "input": ["x"]}]}},  # before the segment
        boundary("2026-11-05T10:00"), summary,
        {"type": "attachment", "attachment": {"type": "hook_success", "hookName": "SessionStart:compact", "command": None, "stdout": "{}"}},
        {"type": "attachment", "attachment": {"type": "hook_success", "hookName": "SessionStart:compact", "command": 7, "stdout": "{}"}},
        {"type": "attachment", "attachment": {"type": "hook_success", "hookName": "SessionStart:compact", "command": "cmgo-hook sessionstart", "stdout": "[1]"}},
        {"type": "attachment", "attachment": {"type": "hook_success", "hookName": "SessionStart:compact", "command": "cmgo-hook sessionstart", "stdout": "null"}},
        {"type": "attachment", "attachment": {"type": "hook_success", "hookName": "SessionStart:compact", "command": "cmgo-hook sessionstart", "stdout": '{"hookSpecificOutput": null}'}},
        {"type": "attachment", "attachment": {"type": "hook_success", "hookName": "SessionStart:compact", "command": "cmgo-hook sessionstart", "stdout": 5}},
        {"type": "attachment", "attachment": {"type": "hook_success", "hookName": "SessionStart:compact", "command": "cmgo-hook sessionstart", "stdout": '{"hookSpecificOutput": [1]}'}},
        {"type": "attachment", "attachment": {"type": "hook_success", "hookName": "SessionStart:compact", "command": "cmgo-hook sessionstart", "stdout": '{"hookSpecificOutput": {"additionalContext": null}}'}},
        hook(9981),
        {"type": "assistant", "requestId": "n1", "message": {"content": [{"type": "tool_use", "name": "Bash", "input": {"command": None}}]}},
        {"type": "assistant", "requestId": "n1b", "message": {"content": [{"type": "tool_use", "name": "Read", "input": ["x"]}, {"type": "tool_use", "name": "Bash", "input": "ls"}, {"type": "tool_use", "name": 5, "input": {}}]}},
        use("n2", "Edit"),
    ]
    (r,) = scan(ev(*N))
    assert r["group"] == "with, after" and r["before_edit"] == 4 and r["orient"] == 0, r  # 4 tool calls before the Edit
    print("self-test ok")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--since", help="UTC ISO time; default: from the start")
    ap.add_argument("--until", help="UTC ISO time, exclusive; default: now")
    ap.add_argument("--a", type=window, metavar="FROM..TO", help="window A of a side-by-side comparison")
    ap.add_argument("--b", type=window, metavar="FROM..TO", help="window B of a side-by-side comparison")
    ap.add_argument("--out", default=DEFAULT_OUT)
    ap.add_argument("--self-test", action="store_true")
    a = ap.parse_args()
    if a.self_test:
        return self_test()
    if bool(a.a) != bool(a.b):
        ap.error("--a and --b go together")
    if a.a and (a.since or a.until):
        ap.error("--since/--until do not combine with --a/--b")
    recs = []
    for f in glob.glob(os.path.join(ROOT, "*", "*.jsonl")):
        if "scratchpad" in f or "mem-observer" in f:
            continue
        with open(f, errors="replace") as fh:
            recs += scan(fh)
    out = compare(recs, a.a, a.b) if a.a else single(recs, a.since and a.since.rstrip("Z"), a.until and a.until.rstrip("Z"))
    text = "\n".join(out)
    print(text)
    os.makedirs(a.out, exist_ok=True)
    with open(os.path.join(a.out, "memab.md"), "w") as fh:
        fh.write(text + "\n")


if __name__ == "__main__":
    sys.exit(main())
