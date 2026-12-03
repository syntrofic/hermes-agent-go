#!/usr/bin/env python3
"""Record `hermes config get` results for every key path of DEFAULT_CONFIG + a seed user config.
Run with the oracle venv python, cwd = upstream checkout, HERMES_HOME = a temp dir.
Usage: config_get_golden.py <seed.yaml> <out.jsonl>"""
import contextlib, io, json, os, shutil, sys
home = os.environ["HERMES_HOME"]
os.makedirs(home, exist_ok=True)
shutil.copy(sys.argv[1], os.path.join(home, "config.yaml"))
from hermes_cli import config as C
yaml = C.yaml
user = yaml.safe_load(open(sys.argv[1]))
def paths(d, prefix=""):
    out = []
    if isinstance(d, dict):
        for k, v in d.items():
            p = f"{prefix}.{k}" if prefix else str(k)
            out.append(p); out += paths(v, p)
    elif isinstance(d, list):
        for i, v in enumerate(d):
            p = f"{prefix}.{i}"; out.append(p); out += paths(v, p)
    return out
keys = []
seen = set()
for src in (C.DEFAULT_CONFIG, user):
    for p in paths(src):
        if p not in seen and not p.startswith("_"): seen.add(p); keys.append(p)
keys += ["nonexistent", "agent.nonexistent", "model.default.deep", "weird.a\\.b", "weird.a.b", "providers.p1.models.grok-4.6.context_length", "custom_list.9", "custom_list.x"]
rows = []
for k in keys:
    for mode in ("plain", "json", "raw"):
        so, se = io.StringIO(), io.StringIO()
        code = 0
        with contextlib.redirect_stdout(so), contextlib.redirect_stderr(se):
            try:
                C.get_config_value(k, as_json=(mode == "json"), raw=(mode == "raw"))
            except SystemExit as e:
                code = e.code if isinstance(e.code, int) else 0
        rows.append({"key": k, "mode": mode, "code": code, "stdout": so.getvalue(), "stderr": se.getvalue()})
with open(sys.argv[2], "w") as f:
    for r in rows: f.write(json.dumps(r, ensure_ascii=False) + "\n")
print(len(rows), "rows")
