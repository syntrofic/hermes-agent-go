#!/usr/bin/env python3
"""Record official v0.23.6 child-process env builders as goldens for internal/proc.

Suite: {"cases": [{"name", "fn", "process_env", "base", "kwargs", "files", "argv"}]}. fn is one of
build (terminal_backends.local.build_subprocess_env), hermes (hermes_subprocess_env), git_env
(hermes_cli._subprocess_compat.noninteractive_git_env), harden (harden_git_argv). Every case runs
in a fresh interpreter with exactly ``process_env`` (``<TMP>`` = a throwaway dir; HOME and
HERMES_HOME default under it), ``files`` written under <TMP>, the hermes bin dir pinned to
/opt/hermes/bin, container detection off, the passwd home pinned to /home/pwuser and the detached
scratch prune disabled. Output values have <TMP> substituted back.
Usage: oracle/venv/bin/python scripts/oracle_proc_env.py <src-hermes> <suite.json> <out.json>"""
import json, os, subprocess, sys, tempfile

SRC, SUITE, OUT = sys.argv[1:4]
CHILD = r'''
import json, os, sys, pwd, types
case = json.loads(sys.stdin.read())
import hermes_constants as HC
HC.is_container = lambda: False
HC._prune_scratch_dir_once = lambda scratch: None
_real_getpwuid = pwd.getpwuid
pwd.getpwuid = lambda uid: types.SimpleNamespace(pw_dir="/home/pwuser")
import terminal_backends.local as L
L._HERMES_BIN_DIR = "/opt/hermes/bin"
L._HERMES_BIN_DIR_IS_PAYLOAD = False
import hermes_cli._subprocess_compat as C
fn, kw = case["fn"], case.get("kwargs") or {}
base = case.get("base")
if fn == "build":
    out = L.build_subprocess_env(base, **kw)
elif fn == "hermes":
    out = L.hermes_subprocess_env(base_env=base, **kw)
elif fn == "git_env":
    out = C.noninteractive_git_env(base)
elif fn == "harden":
    out = C.harden_git_argv(case["argv"])
else:
    raise SystemExit("unknown fn " + fn)
print(json.dumps(out, sort_keys=True))
'''

def sub(v, tmp):
    if isinstance(v, str):
        return v.replace("<TMP>", tmp)
    if isinstance(v, dict):
        return {k: sub(x, tmp) for k, x in v.items()}
    if isinstance(v, list):
        return [sub(x, tmp) for x in v]
    return v

def unsub(v, tmp):
    if isinstance(v, str):
        return v.replace(tmp, "<TMP>")
    if isinstance(v, dict):
        return {k: unsub(x, tmp) for k, x in v.items()}
    if isinstance(v, list):
        return [unsub(x, tmp) for x in v]
    return v

suite = json.load(open(SUITE))
results = []
for case in suite["cases"]:
    with tempfile.TemporaryDirectory(prefix="proc-env-") as tmp:
        tmp = os.path.realpath(tmp)
        penv = {"HOME": "<TMP>/u", "HERMES_HOME": "<TMP>/u/.hermes", "PATH": "/usr/bin:/bin"}
        penv.update(case.get("process_env") or {})
        penv = {k: v for k, v in sub(penv, tmp).items() if v is not None}
        os.makedirs(os.path.join(tmp, "u", ".hermes"), exist_ok=True)
        for rel, text in (case.get("files") or {}).items():
            p = os.path.join(tmp, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            open(p, "w").write(text)
        c = dict(sub(case, tmp))
        r = subprocess.run([sys.executable, "-c", CHILD], input=json.dumps(c), capture_output=True,
                           text=True, cwd=SRC, env=penv, timeout=120)
        if r.returncode != 0:
            raise SystemExit(f"{case['name']}: {r.stderr[-2000:]}")
        got = json.loads(r.stdout.strip().splitlines()[-1])
        scratch = os.path.join(tmp, "u", ".hermes", "cache", "scratch")
        mode = oct(os.stat(scratch).st_mode & 0o777) if os.path.isdir(scratch) else None
        results.append({"name": case["name"], "want": unsub(got, tmp), "scratch_mode": mode})
json.dump({"cases": results}, open(OUT, "w"), indent=1, sort_keys=True)
open(OUT, "a").write("\n")
