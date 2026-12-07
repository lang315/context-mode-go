"""Extract every mcp__cmgo__ctx_search call input from Claude Code transcripts.

Usage: python3 -I tools/audit/ctx_search_inputs.py <out dir> [since YYYY-MM-DD]

Writes <out dir>/replay-inputs.jsonl, one line per call:
{"id", "ts", "cwd", "session", "input"}. The file holds real queries: keep it
local and never commit it. Read-only on ~/.claude/projects. Input for
internal/store TestReplay (REPLAY_IN).
"""
import json,glob,os,sys,collections,datetime
S=sys.argv[1]
SINCE=sys.argv[2] if len(sys.argv)>2 else "2026-11-06"
home=os.path.expanduser("~/.claude/projects")
files=glob.glob(home+"/*/*.jsonl")+glob.glob(home+"/*/*/subagents/*.jsonl")
out=[];seen=set();nf=0
for f in files:
    if os.path.getmtime(f)<datetime.datetime.fromisoformat(SINCE).timestamp(): continue
    nf+=1
    for line in open(f,errors="replace"):
        if "ctx_search" not in line: continue
        try:o=json.loads(line)
        except: continue
        ts=o.get("timestamp","")
        if ts<SINCE: continue
        m=o.get("message")
        if not isinstance(m,dict) or not isinstance(m.get("content"),list): continue
        for c in m["content"]:
            if c.get("type")=="tool_use" and c.get("name")=="mcp__cmgo__ctx_search":
                if c["id"] in seen: continue
                seen.add(c["id"])
                out.append({"id":c["id"],"ts":ts,"cwd":o.get("cwd"),"session":o.get("sessionId"),"input":c.get("input")})
with open(S+"/replay-inputs.jsonl","w") as w:
    for r in out: w.write(json.dumps(r)+"\n")
print("files",nf,"calls",len(out))
keys=collections.Counter();scope=collections.Counter();nq=0;empty=0;src=0;off=0;sort=collections.Counter();cwds=collections.Counter();noq=0;qtype=collections.Counter()
for r in out:
    i=r["input"] or {}
    keys.update(i.keys())
    scope[i.get("scope")]+=1
    sort[i.get("sort")]+=1
    if i.get("source"): src+=1
    if i.get("offset"): off+=1
    qs=i.get("queries")
    if qs is None and "query" in i: qs=[i["query"]]
    if isinstance(qs,str): qtype["str"]+=1; qs=[qs]
    if not qs: noq+=1; continue
    for q in qs:
        nq+=1
        if not str(q).strip(): empty+=1
    cwds[r["cwd"]]+=1
print("keys",dict(keys));print("scope",dict(scope));print("sort",dict(sort))
print("queries",nq,"empty",empty,"calls with source",src,"offset",off,"calls without queries",noq,"qstr",dict(qtype))
print("distinct cwd",len(cwds),"calls per cwd counts",sorted(cwds.values(),reverse=True))
print("sessions",len({r["session"] for r in out}))
