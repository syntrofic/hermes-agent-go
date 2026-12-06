#!/usr/bin/env python3
"""Record official v0.23.6 auth.json store behavior (hermes_cli.auth persistence layer) for
internal/oauth. Each case runs in a fresh interpreter with a temp HOME; ops run in order and the
store files are snapshotted after every op (updated_at masked).

Usage: oracle/venv/bin/python scripts/oracle_oauth_store.py <src-hermes> <suite.json> <out.json>"""
import json, os, re, stat, subprocess, sys, tempfile

SRC, SUITE, OUT = sys.argv[1:4]

CHILD = r'''
import json, os, sys
sys.path.insert(0, os.environ["ORACLE_SRC"])
case = json.loads(sys.stdin.read())
from hermes_cli import auth as A
def call(op):
    k = op["op"]; p = op.get("provider")
    if k == "load": return A._load_auth_store()
    if k == "save_active_provider_state": A._save_active_provider_state(p, op["state"]); return None
    if k == "mark_active_if_unset": A.mark_provider_active_if_unset(p); return None
    if k == "provider_state": return A.get_provider_auth_state(p)
    if k == "read_pool": return A.read_credential_pool(p)
    if k == "write_pool":
        tb = {i: tuple(v) for i, v in (op.get("token_bases") or {}).items()} or None
        return A.write_credential_pool(p, op["entries"], removed_ids=op.get("removed_ids"),
                                       status_cleared_ids=op.get("status_cleared_ids"), token_bases=tb)
    if k == "suppress": A.suppress_credential_source(p, op["source"]); return None
    if k == "unsuppress": return A.unsuppress_credential_source(p, op["source"])
    if k == "is_suppressed": return A.is_source_suppressed(p, op["source"])
    if k == "suppressed": return sorted(A.suppressed_credential_sources(p))
    if k == "clear": return A.clear_provider_auth(p)
    if k == "deactivate": A.deactivate_provider(); return None
    if k == "refresh_write":
        with A._provider_state_transaction(p) as (store, state, source):
            new = dict(state or {}); new.update(op["update"])
            A._save_provider_state_to_source(store, p, new, source)
            return {"read": state, "source": None if source is None else os.path.relpath(source, os.environ["HOME"])}
    raise SystemExit("unknown op " + k)
out = []
for op in case["ops"]:
    try:
        r = call(op)
        if isinstance(r, dict) and "updated_at" in r:
            r["updated_at"] = "<TS>"
        out.append({"result": r})
    except Exception as e:
        out.append({"error": type(e).__name__ + ": " + str(e).replace(os.environ["HOME"], "<HOME>")})
    print(json.dumps(out[-1]), flush=True)
'''

TS = re.compile(r'"updated_at": "[^"]*"')

def snap(home):
    files = {}
    for root, _, names in os.walk(home):
        for n in names:
            if not (n.startswith("auth") or n.startswith(".auth")):
                continue
            p = os.path.join(root, n)
            rel = os.path.relpath(p, home)
            raw = open(p, "rb").read().decode("utf-8", "replace")
            mode = stat.S_IMODE(os.stat(p).st_mode)
            files[rel] = {"text": TS.sub('"updated_at": "<TS>"', raw), "mode": oct(mode)}
    return files

suite = json.load(open(SUITE))
results = []
for case in suite:
    home = tempfile.mkdtemp(prefix="oauth-store-")
    root = os.path.join(home, ".hermes")
    hh = root if case.get("profile") is None else os.path.join(root, "profiles", case["profile"])
    os.makedirs(hh, exist_ok=True)
    written = {}
    for rel, content in (case.get("files") or {}).items():
        p = os.path.join(home, rel)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        written[rel] = content if isinstance(content, str) else json.dumps(content, indent=2)
        with open(p, "w", encoding="utf-8") as f:
            f.write(written[rel])
    env = {"HOME": home, "HERMES_HOME": hh, "PATH": "/usr/bin:/bin", "ORACLE_SRC": SRC, "LANG": "C.UTF-8",
           "PYTHONDONTWRITEBYTECODE": "1"}
    steps = []
    os.umask(0o022)
    proc = subprocess.run([sys.executable, "-c", CHILD], input=json.dumps(case), env=env, cwd=SRC,
                          capture_output=True, text=True, timeout=120)
    lines = [l for l in proc.stdout.splitlines() if l.startswith("{")]
    if proc.returncode != 0 or len(lines) != len(case["ops"]):
        raise SystemExit(f"{case['name']}: rc={proc.returncode} {proc.stderr[-2000:]}")
    results.append({**case, "files": written, "steps": [json.loads(l) for l in lines], "final_files": snap(home)})
with open(OUT, "w") as f:
    json.dump(results, f, indent=1, ensure_ascii=False)
    f.write("\n")
