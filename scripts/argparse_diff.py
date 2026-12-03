#!/usr/bin/env python3
"""Differential test of the Go argparse port vs the live Python parser.
Usage: argparse_diff.py <go-argparse-dump-binary>   (run with the oracle venv python, cwd = upstream checkout)"""
import contextlib, io, json, os, subprocess, sys, random
os.environ["COLUMNS"] = "100"
from hermes_cli import main as M
parser, subs = M._build_cli_parser()
spec = json.load(open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "internal", "cli", "cli_spec.json")))

def cases():
    out = [[]]
    def walk(node, path):
        base = path
        out.append(base + ["--help"]); out.append(base + ["-h"]); out.append(base + ["--bogus-flag"]); out.append(base + ["-Z"])
        for a in node["actions"]:
            if a["kind"] == "_SubParsersAction":
                out.append(base + ["nosuchcmd"])
                out.append(base + ["a"])
                for k in a["children"]:
                    walk(k, base + [k["name"]])
                    for al in k["aliases"]: out.append(base + [al, "--help"])
                continue
            for o in a["option_strings"]:
                if o in ("-h", "--help"): continue
                n = a["nargs"]
                if n == 0: out.append(base + [o]); out.append(base + [o, "extra"])
                else:
                    vals = a["choices"] or ["1", "x", "-5", "2.5"]
                    for v in (vals + ["zzz"])[:4]:
                        out.append(base + [o, v])
                        if o.startswith("--"): out.append(base + [o + "=" + v])
                    out.append(base + [o])
                    if o.startswith("--") and len(o) > 5: out.append(base + [o[:len(o)-1], "1"])
        # positional-only arities
        out.append(base + ["p1"]); out.append(base + ["p1", "p2", "p3"])
    walk(spec, [])
    return out

OPAQUE = set()
def _collect(n):
    OPAQUE.update(n.get("defaults_opaque", []))
    for a in n["actions"]:
        for k in a.get("children", []): _collect(k)
_collect(spec)

def run_py(argv):
    so, se = io.StringIO(), io.StringIO()
    code = 0; ns = None
    with contextlib.redirect_stdout(so), contextlib.redirect_stderr(se):
        try:
            ns = parser.parse_args(argv)
        except SystemExit as e:
            code = e.code if isinstance(e.code, int) else (0 if e.code is None else 1)
    if ns is not None:
        d = {k: v for k, v in vars(ns).items() if k != "func" and k not in OPAQUE and not callable(v)}
        ns = json.loads(json.dumps(d, default=lambda o: str(o) if isinstance(o, os.PathLike) else repr(o)))
    return {"code": code, "stdout": so.getvalue(), "stderr": se.getvalue(), "ns": ns}

cs = cases()
random.seed(1)
inp = "\n".join(json.dumps(c) for c in cs) + "\n"
go = subprocess.run([sys.argv[1]], input=inp, capture_output=True, text=True, env=dict(os.environ))
if go.returncode != 0: print(go.stderr); sys.exit(1)
gl = [json.loads(l) for l in go.stdout.splitlines()]
bad = 0
import hashlib
golden = []
for c, g in zip(cs, gl):
    p = run_py(c)
    golden.append({"argv": c, "code": p["code"], "stdout": p["stdout"] if len(p["stdout"]) < 400 else "sha256:" + hashlib.sha256(p["stdout"].encode()).hexdigest(), "stderr": p["stderr"] if len(p["stderr"]) < 400 else "sha256:" + hashlib.sha256(p["stderr"].encode()).hexdigest(), "ns": p["ns"]})
    if p != g:
        bad += 1
        if bad <= int(os.environ.get("SHOW", "8")):
            print("MISMATCH", c)
            for k in ("code", "stdout", "stderr", "ns"):
                if p[k] != g[k]:
                    if k == "ns" and p[k] and g[k]:
                        pk, gk = p[k], g[k]
                        print("   ns diff:", {x: (pk.get(x, "<absent>"), gk.get(x, "<absent>")) for x in set(pk) | set(gk) if pk.get(x, "<absent>") != gk.get(x, "<absent>")})
                    else:
                        print("  ", k, "py=", repr(p[k])[:600], "\n   ", k, "go=", repr(g[k])[:600])
print("cases", len(cs), "mismatches", bad)

if os.environ.get("WRITE_GOLDEN"):
    with open(os.environ["WRITE_GOLDEN"], "w") as f:
        for g in golden: f.write(json.dumps(g, ensure_ascii=False) + "\n")
