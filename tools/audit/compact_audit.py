#!/usr/bin/env python3
"""Bash compaction effect (bash-compact spec §5, subagent-compact spec §6).
Read-only on ~/.claude.
    python3 -I compact_audit.py [--since 2026-10-28] [--self-test]
Main session and subagents are reported apart. M1 saved: subagents from the
transcripts (the pointer's (<n> B) minus the replacement's bytes, capped at
30000, 0 for a Claude Code persisted file); main session = bash-compact kept
bytes (DB) minus subagent M1. M2 recovery = share of compactions followed
within 3 tool calls by a Read of the named file or a Bash command naming it, a
ctx_search naming the handle, or a re-run of the same command (with or without
# cmgo:full). Only a Bash result that ends with the pointer counts, so a result
that quotes one does not.
M3 net = M1 - bytes those recovering calls returned.
"""
import argparse, glob, json, os, re, shutil, sqlite3, sys, tempfile

HOME = os.path.expanduser("~")
DB = os.path.join(HOME, ".claude", "cmgo", "cmgo.db")
ROOT = os.path.join(HOME, ".claude", "projects")
# The pointer at the end of a compacted result, every form cmgo-hook prints:
# the file line (Full output/stdout, either parenthesis) then the handle line;
# the handle line alone with the Verbatim re-run sentence; and the handle line
# with the older persisted-file sentence (compact.PersistedLine, before
# subagent-compact). Anchored at the end: quoting one is not a compaction.
QUOTED = r'"(?:[^"\\]|\\.)*"'
POINTER_RE = re.compile(
    r'(?:Full (?:output|stdout): (' + QUOTED + r') \((?:Read it with offset and limit; they count lines\.'
    r'|a line is too long for Read; use ctx_search\.)\)\n)?'
    r'ctx_search\(\{queries:\[[^\n]*\], source:"(s[0-9a-z]+)"\}\) \((\d+) B\); queries:\[""\] is in order\.'
    r'(?: Verbatim: re-run the command with "# cmgo:full" at the end\.'
    r'| The whole output is also in (' + QUOTED + r'); Read it with offset and limit\.)?\s*\Z')
WINDOW = 3
KEPT_MAX = 30000  # compact.MaxBytes
SUB_MIN = 200  # subagent compactions before a verdict (Q162)


def norm(cmd):
    return " ".join(cmd.replace("# cmgo:full", "").split())


def size(content):
    if isinstance(content, str):
        return len(content.encode())
    return sum(len(x.get("text", "").encode()) for x in content or [] if isinstance(x, dict))


def scan(lines, since=""):
    """Compactions and their recovery from one transcript's JSON lines;
    messages stamped before since are skipped. Each is (handle, recovered,
    back, edited, full, own, persisted): full is the pointer's (<n> B), own the
    replacement's bytes, persisted whether the file line names a Claude Code
    file (not cmgo-*.txt)."""
    calls, results, order = {}, {}, []
    for line in lines:
        try:
            m = json.loads(line)
        except ValueError:
            continue
        if m.get("timestamp", since) < since:
            continue
        if m.get("type") == "api-request-blob":  # a copy of the request, no timestamp: not new calls
            continue
        content = (m.get("message") or {}).get("content")
        if not isinstance(content, list):
            continue
        for x in content:
            if not isinstance(x, dict):
                continue
            if x.get("type") == "tool_use":
                calls[x["id"]] = (x["name"], x.get("input") or {})
                order.append(x["id"])
            elif x.get("type") == "tool_result":
                results[x.get("tool_use_id")] = x.get("content")
    out = []
    for i, cid in enumerate(order):
        name, inp = calls[cid]
        res = results.get(cid)
        text = res if isinstance(res, str) else " ".join(y.get("text", "") for y in res or [] if isinstance(y, dict))
        pm = POINTER_RE.search(text or "") if name == "Bash" else None
        if not pm:
            continue
        file_q, handle, full, old_q = pm.group(1), pm.group(2), int(pm.group(3)), pm.group(4)
        path = json.loads(file_q or old_q) if (file_q or old_q) else None
        persisted = path is not None and not re.fullmatch(r"cmgo-.*\.txt", os.path.basename(path))
        back = 0
        recovered = edited = False
        edit_seen = False
        for nid in order[i + 1:i + 1 + WINDOW]:
            n2, i2 = calls[nid]
            edit_seen = edit_seen or n2 in ("Edit", "Write", "MultiEdit")
            rerun = n2 == "Bash" and norm(i2.get("command", "")) == norm(inp.get("command", ""))
            read = path is not None and (n2 == "Read" and i2.get("file_path") == path
                                         or n2 == "Bash" and path in i2.get("command", ""))
            if (n2.endswith("ctx_search") and i2.get("source") == handle) or rerun or read:
                recovered = True
                edited = edited or (rerun and edit_seen)
                back += size(results.get(nid))
        out.append((handle, recovered, back, edited, full, size(res), persisted))
    return out


def m1(found):
    """Bytes kept out of context by these compactions, as the hook counts kept."""
    return sum(0 if f[6] else min(max(f[4] - f[5], 0), KEPT_MAX) for f in found)


def sub_verdict(n, m2, m3):
    """Subagent rollback rule (Q151, Q162)."""
    if n < SUB_MIN:
        return f"not enough data ({n} of {SUB_MIN} compactions)"
    if m3 < 0 or m2 > 0.3:
        return "roll back: default off (Q151)"
    return "keep"


def block(name, found, saved):
    """Prints M1-M3 of one group; returns (n, m2, m3)."""
    n = len(found)
    rec = sum(1 for f in found if f[1])
    back = sum(f[2] for f in found)
    m2 = rec / n if n else 0.0
    m3 = saved - back
    print(f"{name}: {n} compactions in the transcripts")
    print(f"  M1 saved: {saved} bytes")
    print(f"  M2 recovery: {rec} of {n} ({100 * m2:.0f}%), bringing back {back} bytes")
    print(f"  of which re-runs after an Edit/Write: {sum(1 for f in found if f[3])}")
    print(f"  M3 net: {m3} bytes ({100 * m3 / max(1, saved):.0f}% of M1)")
    return n, m2, m3


def P(handle, n=100, path=None, old=False, head="Full output", how="Read it with offset and limit; they count lines.", persisted_old=None):
    """A compaction pointer as cmgo-hook prints it (subagent-compact spec §3)."""
    line = 'ctx_search({queries:["i"], source:"%s"}) (%d B); queries:[""] is in order.' % (handle, n)
    if old:
        return "head\n\n" + line + ' Verbatim: re-run the command with "# cmgo:full" at the end.'
    if persisted_old:
        return "head\n\n" + line + " The whole output is also in %s; Read it with offset and limit." % json.dumps(persisted_old)
    return "head\n\n%s: %s (%s)\n%s" % (head, json.dumps(path), how, line)


def self_test():
    def use(i, name, inp, typ=None):
        m = {"message": {"content": [{"type": "tool_use", "id": i, "name": name, "input": inp}]}}
        if typ:
            m["type"] = typ
        return m

    def res(i, content, typ=None):
        m = {"message": {"content": [{"type": "tool_result", "tool_use_id": i, "content": content}]}}
        if typ:
            m["type"] = typ
        return m

    t = [
        use("a", "Bash", {"command": "go test ./..."}), res("a", P("sa", path="/x/cmgo-a.txt")),
        use("b", "mcp__cmgo__ctx_search", {"queries": ["q"], "source": "sa"}), res("b", "12345"),
        use("c", "Bash", {"command": "ls"}), res("c", P("sc", old=True)),
        use("d", "Bash", {"command": "ls   # cmgo:full"}), res("d", "abc"),
        use("e", "Bash", {"command": "pwd"}), res("e", P("se", path="/x/cmgo-e.txt")),
        {"message": {"content": ["junk", {"type": "tool_use", "id": "f", "name": "Bash", "input": {"command": "cmd1"}}]}},
        res("f", P("sf", old=True)),
        use("g", "Bash", {"command": "x1"}), use("h", "Bash", {"command": "x2"}), use("i", "Bash", {"command": "x3"}),
        use("j", "mcp__cmgo__ctx_search", {"queries": ["q"], "source": "sf"}),
        use("k", "Bash", {"command": "cmd2"}), res("k", P("s1", path="/x/cmgo-k.txt")),
        use("l", "mcp__cmgo__ctx_search", {"queries": ["q"], "source": "s12"}),
        use("m", "Bash", {"command": "cmd3"}), res("m", P("sm", path="/x/cmgo-m.txt")),
        use("n", "Bash", {"command": "cmd4"}),
        use("p", "Bash", {"command": "cmd5"}), res("p", P("sp", old=True)),
        use("q", "Edit", {}),
        use("r", "Bash", {"command": "cmd5"}), res("r", "xy"),
        use("s", "Bash", {"command": "make"}, "assistant"), res("s", P("ss", path="/x/cmgo-s.txt"), "user"),
        # an API request copy of the conversation: not a second call, not a re-run
        use("s", "Bash", {"command": "make"}, "api-request-blob"),
        # the file line names the file; a Read of it recovers, an unrelated Read does not
        use("t1", "Bash", {"command": "go vet"}), res("t1", P("s1a", 20000, "/x/cmgo-t1.txt")),
        use("t2", "Read", {"file_path": "/x/cmgo-t1.txt", "offset": 10}), res("t2", "0123456789"),
        use("u1", "Bash", {"command": "go build"}), res("u1", P("s2b", 20000, "/x/cmgo-u1.txt")),
        use("u2", "Read", {"file_path": "/x/other.txt"}), res("u2", "zz"),
        # Claude Code's persisted file (not cmgo-*.txt), with a quote in the path
        use("v1", "Bash", {"command": "seq"}), res("v1", [{"type": "text", "text": P("s3c", 90000, '/x/"q"/bg72.txt')}]),
    ]
    got = [(h, r, b, e) for h, r, b, e, *_ in scan(json.dumps(x) for x in t)]
    assert got == [("sa", True, 5, False), ("sc", True, 3, False), ("se", False, 0, False),
                   ("sf", False, 0, False), ("s1", False, 0, False), ("sm", False, 0, False),
                   ("sp", True, 2, True), ("ss", False, 0, False),
                   ("s1a", True, 10, False), ("s2b", False, 0, False), ("s3c", False, 0, False)], got
    found = scan(json.dumps(x) for x in t)
    by = {f[0]: f for f in found}
    t1 = by["s1a"]
    assert t1[4] == 20000 and t1[5] == len(P("s1a", 20000, "/x/cmgo-t1.txt").encode()) and t1[6] is False, t1
    assert by["s3c"][6] is True and by["sc"][6] is False, (by["s3c"], by["sc"])
    assert m1([t1]) == 20000 - t1[5] and m1([by["s3c"]]) == 0, m1([t1])
    assert m1([("sx", False, 0, False, 90000, 500, False)]) == 30000
    assert norm("ls   # cmgo:full") == "ls"
    assert sub_verdict(199, 0.9, -1).startswith("not enough data")
    assert sub_verdict(200, 0.31, 1) == sub_verdict(200, 0.1, -1) == "roll back: default off (Q151)"
    assert sub_verdict(200, 0.3, 0) == "keep"

    # Every pointer form; a Bash command naming the file recovers; a result
    # that only quotes a pointer is not a compaction.
    t = [
        use("w1", "Bash", {"command": "go test"}), res("w1", P("s4", 9000, "/x/f.txt", head="Full stdout")),
        use("w2", "Bash", {"command": "grep -n FAIL '/x/f.txt'"}), res("w2", "1234"),
        use("y1", "Bash", {"command": "jq ."}), res("y1", P("s5", 9000, "/x/cmgo-y1.txt", how="a line is too long for Read; use ctx_search.")),
        use("z1", "Bash", {"command": "make all"}), res("z1", P("s6", 9000, persisted_old="/x/bg1.txt")),
        use("z2", "Read", {"file_path": "/x/bg1.txt"}), res("z2", "abc"),
        use("q1", "Bash", {"command": "grep ctx_search log"}), res("q1", P("s7", old=True) + "\nmore output after the quote\n"),
        use("q2", "Bash", {"command": "cat t.jsonl"}), res("q2", "x " + P("s8", path="/x/cmgo-q.txt") + " y"),
    ]
    got = [(f[0], f[1], f[2], f[6]) for f in scan(json.dumps(x) for x in t)]
    assert got == [("s4", True, 4, True), ("s5", False, 0, False), ("s6", True, 3, True)], got

    # run() on a fixture dir: the verdict path, the -private-tmp skip, and a
    # negative main M1. Never ~/.claude.
    import contextlib, io
    with tempfile.TemporaryDirectory() as d:
        root = os.path.join(d, "projects")

        def transcript(rel, n, prefix):
            p = os.path.join(root, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "w") as fh:
                for i in range(n):
                    fh.write(json.dumps(use(f"{prefix}{i}", "Bash", {"command": f"c{i}"})) + "\n")
                    fh.write(json.dumps(res(f"{prefix}{i}", P(f"s{prefix}{i}", 20000, f"/x/cmgo-{prefix}{i}.txt"))) + "\n")

        transcript("-p/sess.jsonl", 200, "m")
        transcript("-p/sess/subagents/agent-1.jsonl", 200, "a")
        transcript("-private-tmp-x/sess/subagents/agent-2.jsonl", 50, "t")
        sub_m1 = m1(scan(open(os.path.join(root, "-p/sess/subagents/agent-1.jsonl"))))

        def report(kept):
            db = os.path.join(d, f"cmgo-{kept}.db")
            c = sqlite3.connect(db)
            c.execute("CREATE TABLE tool_stats (tool TEXT, calls INT, bytes_kept INT, window TEXT, updated_at TEXT, project TEXT)")
            c.execute("INSERT INTO tool_stats VALUES ('bash-compact', 400, ?, 'w', '2026-12-10', '/p')", (kept,))
            c.commit()
            c.close()
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                run(db, root, "2026-10-28")
            return out.getvalue()

        r = report(sub_m1 + 1000000)
        assert "transcripts 200 main, 200 subagent" in r and "subagent verdict: keep" in r, r
        assert "verdict: keep (spec §5)" in r and "warning" not in r, r
        r = report(sub_m1 - 1)
        assert "warning: main session M1 is negative" in r and "verdict: not enough data (main session M1 is negative)" in r, r
    print("self-test ok")


def run(db_path, root, since):
    """Prints the report for the DB at db_path (read through a temp copy) and
    the transcripts under root."""
    tmp = tempfile.mkdtemp(prefix="cmgo-compact-audit-")
    try:
        db = os.path.join(tmp, "cmgo.db")
        shutil.copy(db_path, db)
        if os.path.exists(db_path + "-wal"):
            shutil.copy(db_path + "-wal", db + "-wal")
        c = sqlite3.connect(db)
        calls, kept, sessions = c.execute(
            "SELECT coalesce(sum(calls),0), coalesce(sum(bytes_kept),0), count(DISTINCT window) FROM tool_stats WHERE tool = 'bash-compact' AND updated_at >= ?"
            " AND coalesce(project, '') NOT LIKE '%scratchpad%' AND coalesce(project, '') NOT LIKE '/private/tmp%'",
            (since,)).fetchone()
        c.close()
    finally:
        shutil.rmtree(tmp, ignore_errors=True)

    def scan_all(pattern):
        out = []
        for f in glob.glob(os.path.join(root, pattern)):
            slug = os.path.relpath(f, root).split(os.sep)[0]
            # the DB query skips the same test projects
            if "scratchpad" in f or "mem-observer" in f or slug.startswith("-private-tmp"):
                continue
            with open(f, errors="replace") as fh:
                out += scan(fh, since)
        return out

    found = scan_all(os.path.join("*", "*.jsonl"))
    sub = scan_all(os.path.join("*", "*", "subagents", "agent-*.jsonl"))
    sub_m1 = m1(sub)
    main_m1 = kept - sub_m1
    print(f"compactions: DB {calls} calls in {sessions} sessions; transcripts {len(found)} main, {len(sub)} subagent")
    n, m2, m3 = block("main session", found, main_m1)
    sn, sm2, sm3 = block("subagents", sub, sub_m1)
    if abs(calls - n - sn) > 0.1 * max(calls, n + sn):
        print(f"warning: DB and transcript counts differ (DB {calls}, transcripts {n} + {sn})")
    print("lost output: not measured here; check hook-errors.log and a sample of compacted results by hand (spec §5)")
    print(f"subagent verdict: {sub_verdict(sn, sm2, sm3)}")
    if main_m1 < 0:
        print(f"warning: main session M1 is negative (DB kept {kept} < subagent M1 {sub_m1})")
        print("verdict: not enough data (main session M1 is negative)")
    elif n < 200:
        print(f"verdict: not enough data ({n} of 200 compactions)")
    elif m2 > 0.5 or m3 < 0:
        print("verdict: remove (spec §5)")
    elif m2 > 0.3:
        print("verdict: raise the default threshold to 8192 once (spec §5)")
    elif m3 >= 0.5 * main_m1:
        print("verdict: keep (spec §5), if the manual lost-output check is clean")
    else:
        print("verdict: undecided by spec §5 (M2 <= 30% but M3 < 50% of M1); the owner decides")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--since", default="2026-10-28")
    ap.add_argument("--self-test", action="store_true")
    a = ap.parse_args()
    if a.self_test:
        return self_test()
    run(DB, ROOT, a.since)


if __name__ == "__main__":
    sys.exit(main())
