#!/usr/bin/env python3
"""Record official v0.23.6 CLI behavior on throwaway homes as goldens (generic harness).

A suite is a JSON file: {"cases": [{"name", "files": {relpath: text}, "steps": [{"argv", "stdin"}],
"watch": [relpath, ...]}]}. Each case gets HOME=<tmp>/u and HERMES_HOME=<tmp>/u/.hermes, writes
`files` under HERMES_HOME, runs each step with the official CLI, and records stdout (tmp path
replaced by <HOME>), exit code, and the watched files after each step (YAML parsed to data;
missing = null). Usage: oracle/venv/bin/python scripts/oracle_home_cases.py <src-hermes> <suite.json> <out.json>
"""
import json, os, subprocess, sys, tempfile
from ruamel.yaml import YAML
_Y = YAML(typ="safe", pure=True)

SRC, SUITE, OUT = sys.argv[1:4]
HERMES = os.path.join(os.path.dirname(sys.executable), "hermes")
suite = json.load(open(SUITE))

def watched(hh, rel):
    p = os.path.join(hh, rel)
    if os.path.isdir(p):
        return sorted(os.listdir(p))
    if not os.path.exists(p):
        return None
    text = open(p, encoding="utf-8").read()
    mode = oct(os.stat(p).st_mode & 0o777)
    if rel.endswith((".yaml", ".yml")):
        return {"yaml": _Y.load(text), "raw": text, "mode": mode}
    return {"text": text, "mode": mode}

out = []
for case in suite["cases"]:
    with tempfile.TemporaryDirectory() as tmp:
        home = os.path.join(tmp, "u")
        hh = os.path.join(home, ".hermes")
        os.makedirs(hh)
        for rel, text in case.get("files", {}).items():
            p = os.path.join(hh, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            open(p, "w", encoding="utf-8").write(text)
        steps = []
        for st in case["steps"]:
            env = {"PATH": os.environ["PATH"], "HOME": home, "HERMES_HOME": hh, "TZ": "UTC",
                   "LANG": "C.UTF-8", "NO_COLOR": "1", "TERM": "dumb", "COLUMNS": "100"}
            env.update(st.get("env", {}))
            p = subprocess.run([HERMES, *st["argv"]], input=st.get("stdin", ""), capture_output=True,
                               text=True, env=env, cwd=tmp, timeout=120)
            steps.append({"argv": st["argv"], "stdin": st.get("stdin", ""), "env": st.get("env", {}), "exit": p.returncode,
                          "stdout": p.stdout.replace(home, "<HOME>"),
                          "files": {rel: watched(hh, rel) for rel in case.get("watch", [])}})
            if p.stderr.strip():
                print(f"[{case['name']}] stderr: {p.stderr.strip()[:200]}", file=sys.stderr)
        out.append({"name": case["name"], "files": case.get("files", {}), "watch": case.get("watch", []), "steps": steps})
json.dump(out, open(OUT, "w"), indent=1, ensure_ascii=False)
print(len(out), "cases ->", OUT)
