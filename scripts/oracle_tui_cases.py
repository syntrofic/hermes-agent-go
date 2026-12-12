#!/usr/bin/env python3
"""Record official v0.23.6 tui_gateway JSON-RPC behavior on throwaway homes (lane 08 harness).

A suite is a JSON file: {"cases": [{"name", "files": {relpath: text}, "sql": {relpath: [stmt]},
"setup": [sh], "env": {k: v}, "requests": [{"method", "params"} | {"raw": "<line>"}], "watch": [rel],
"scrub": [regex], "scrub_map": [[pat, repl]], "events": bool}]}. Each case gets HOME=<tmp>/u, HERMES_HOME=<tmp>/u/.hermes and
cwd=<tmp>/w, spawns `python -m tui_gateway.entry` (stdio transport) and sends the requests one at a
time with ids 1..n, waiting for each response (async pool handlers included). It records each
response frame (tmp paths -> <HOME>/<TMP>, scrub regexes -> <SCRUB>), the event frames seen while
waiting when "events" is set, and the watched files after the last request (same watch syntax as
oracle_home_cases.py: plain file, dir listing, YAML, "sql:<rel>|<query>").
Usage: oracle/venv/bin/python scripts/oracle_tui_cases.py <src-hermes> <suite.json> <out.json>
"""
import json, os, re, select, sqlite3, subprocess, sys, tempfile, time
from ruamel.yaml import YAML
_Y = YAML(typ="safe", pure=True)

SRC, SUITE, OUT = sys.argv[1:4]
SRC = os.path.abspath(SRC)
suite = json.load(open(SUITE))


def watched(hh, rel):
    if rel.startswith("sql:"):
        path, query = rel[4:].split("|", 1)
        if not os.path.exists(os.path.join(hh, path)):
            return None
        c = sqlite3.connect(os.path.join(hh, path))
        rows = [list(r) for r in c.execute(query)]
        c.close()
        return rows
    p = os.path.join(hh, rel)
    if os.path.isdir(p):
        return sorted(os.listdir(p))
    if not os.path.exists(p):
        return None
    text = open(p, encoding="utf-8").read()
    mode = oct(os.stat(p).st_mode & 0o777)
    if rel.endswith((".yaml", ".yml")):
        return {"yaml": _Y.load(text), "raw": text, "mode": mode}
    if rel.endswith(".json"):
        try:
            return {"json": json.loads(text), "mode": mode}
        except ValueError:
            pass
    return {"text": text, "mode": mode}


def clean(obj, home, tmp, scrub, scrub_map=None):
    text = json.dumps(obj, ensure_ascii=False).replace(home, "<HOME>").replace(tmp, "<TMP>")
    for pat in scrub or []:
        text = re.sub(pat, "<SCRUB>", text)
    for item in scrub_map or []:
        if isinstance(item, (list, tuple)) and len(item) == 2:
            text = re.sub(item[0], item[1], text)
    return json.loads(text)


class Gateway:
    def __init__(self, env, cwd):
        self.p = subprocess.Popen([sys.executable, "-m", "tui_gateway.entry"], stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env, cwd=cwd)
        self.buf = b""

    def frame(self, deadline):
        while b"\n" not in self.buf:
            left = deadline - time.time()
            if left <= 0:
                return None
            r, _, _ = select.select([self.p.stdout], [], [], left)
            if not r:
                return None
            chunk = os.read(self.p.stdout.fileno(), 65536)
            if not chunk:
                return None
            self.buf += chunk
        line, self.buf = self.buf.split(b"\n", 1)
        return json.loads(line) if line.strip() else self.frame(deadline)

    def send(self, line):
        self.p.stdin.write(line.encode() + b"\n")
        self.p.stdin.flush()

    def close(self):
        try:
            self.p.stdin.close()
            self.p.wait(timeout=10)
        except Exception:
            self.p.kill()
        return self.p.stderr.read().decode(errors="replace")


out = []
for case in suite["cases"]:
    with tempfile.TemporaryDirectory() as tmp:
        home = os.path.join(tmp, "u")
        hh = os.path.join(home, ".hermes")
        cwd = os.path.join(tmp, "w")
        os.makedirs(hh)
        os.makedirs(cwd)
        for rel, text in case.get("files", {}).items():
            p = os.path.join(hh, rel.replace("<TMP>", tmp))
            os.makedirs(os.path.dirname(p), exist_ok=True)
            open(p, "w", encoding="utf-8").write(text.replace("<TMP>", tmp))
        if case.get("sessions_sql"):
            bootstrap = """
import os, sys
from pathlib import Path
from persistence_assembly import open_persistence, profile_scope
open_persistence(profile_scope(home=Path(os.environ["HERMES_HOME"])), eager=True)
"""
            subprocess.run([sys.executable, "-c", bootstrap], cwd=cwd, check=True,
                           env={"PATH":os.environ["PATH"], "PYTHONPATH":SRC, "HOME":home,
                                "HERMES_HOME":hh, "TZ":"UTC", "PYTHONDONTWRITEBYTECODE":"1"})
            c = sqlite3.connect(os.path.join(hh, "state.db"))
            try:
                for q in case["sessions_sql"]:
                    c.execute(q.replace("<TMP>", tmp))
                c.commit()
            finally:
                c.close()
        for rel, stmts in case.get("sql", {}).items():
            p = os.path.join(hh, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            c = sqlite3.connect(p)
            for q in stmts:
                c.execute(q)
            c.commit()
            c.close()
        env = {"PATH": os.environ["PATH"], "HOME": home, "HERMES_HOME": hh, "TZ": "UTC", "LANG": "C.UTF-8",
               "NO_COLOR": "1", "TERM": "dumb", "PYTHONPATH": SRC, "PYTHONDONTWRITEBYTECODE": "1"}
        env.update({k: v.replace("<TMP>", tmp) for k, v in case.get("env", {}).items()})
        for cmd in case.get("setup", []):
            subprocess.run(["sh", "-c", cmd.replace("<TMP>", tmp)], cwd=hh, check=True, env=env)
        scrub = case.get("scrub", [])
        gw = Gateway(env, cwd)
        ready = gw.frame(time.time() + 60)
        steps = []
        for i, req in enumerate(case["requests"], 1):
            if "raw" in req:
                gw.send(req["raw"].replace("<TMP>", tmp))
            else:
                params = json.loads(json.dumps(req.get("params", {})).replace("<TMP>", tmp))
                gw.send(json.dumps({"jsonrpc": "2.0", "id": i, "method": req["method"], "params": params}))
            events, resp = [], None
            deadline = time.time() + req.get("timeout", 60)
            while True:
                f = gw.frame(deadline)
                if f is None:
                    break
                if f.get("method") == "event":
                    events.append(f)
                    continue
                if "id" in f and ("result" in f or "error" in f) and "method" not in f:
                    resp = f
                    break
                events.append(f)  # server->client request
            scrub_map = case.get("scrub_map")
            rec = {"request": req, "response": clean(resp, home, tmp, scrub, scrub_map)}
            if case.get("events"):
                rec["events"] = clean(events, home, tmp, scrub, scrub_map)
            steps.append(rec)
        err = gw.close()
        if err.strip():
            print(f"[{case['name']}] stderr: {err.strip()[-300:]}", file=sys.stderr)
        out.append({**({"sessions_sql": case["sessions_sql"]} if case.get("sessions_sql") else {}), "name": case["name"], "files": case.get("files", {}), "sql": case.get("sql", {}),
                    "setup": case.get("setup", []), "env": case.get("env", {}), "scrub": scrub,
                    "scrub_map": case.get("scrub_map") or [],
                    "events": bool(case.get("events")), "watch": case.get("watch", []),
                    "ready": ready is not None and ready.get("params", {}).get("type") == "gateway.ready",
                    "steps": steps, "files_after": clean({rel: watched(hh, rel) for rel in case.get("watch", [])}, home, tmp, scrub, case.get("scrub_map"))})
json.dump(out, open(OUT, "w"), indent=1, ensure_ascii=False)
print(len(out), "cases ->", OUT)
