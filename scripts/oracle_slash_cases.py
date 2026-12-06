#!/usr/bin/env python3
"""Record official v0.23.6 classic-CLI slash commands (HermesCLI.process_command) as goldens.

A suite is {"cases": [{"name", "files": {relpath: text}, "setup": [sh lines run in <TMP>/w],
"steps": [{"cmd": "/x args", "stdin": "..."}], "watch": [relpath under HERMES_HOME], "scrub": [regex]}]}.
Each case runs in a fresh Python process with HOME=<tmp>/u, HERMES_HOME=<tmp>/u/.hermes and cwd <tmp>/w
(no agent; the driver runs in its own network namespace with loopback only, and the model base_url points at a closed 127.0.0.1 port). For each step it records
stdout with ANSI stripped and tmp paths replaced, the handler's return (False = exit), and watched
files after the step. Usage:
  oracle/venv/bin/python scripts/oracle_slash_cases.py <src-hermes> <suite.json> <out.json>
"""
import json, os, re, subprocess, sys, tempfile

ANSI = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07|\x1b[()][0-9A-B]")
MARK = "\x1e@@STEP@@"
# No network but loopback: official handlers such as /login would otherwise reach real services.
def _net_isolate():
    # Fail closed: every recording must run with only loopback, so a missing unshare
    # (or a kernel that refuses user namespaces) aborts instead of calling real services.
    try:
        p = subprocess.run(["unshare", "-rn", "true"], capture_output=True, text=True, timeout=5)
    except FileNotFoundError as e:
        raise SystemExit("oracle_slash_cases: unshare not found — refuse to record without network isolation") from e
    if p.returncode != 0:
        raise SystemExit(f"oracle_slash_cases: unshare -rn failed (rc={p.returncode}): {p.stderr.strip() or p.stdout.strip()}")
    return ["unshare", "-rn", "sh", "-c", "ip link set lo up 2>/dev/null; exec \"$@\"", "netns"]
NET_ISOLATE = None  # filled in main() after the probe

def driver(src, steps_json):
    sys.path.insert(0, src)
    os.chdir(os.environ["ORACLE_CWD"])
    steps = json.loads(steps_json)
    import cli
    c = cli.HermesCLI()
    for st in steps:
        sys.stdout.write(MARK + "\n"); sys.stdout.flush()
        if "stdin" in st:
            r, w = os.pipe(); os.write(w, st["stdin"].encode()); os.close(w); os.dup2(r, 0); sys.stdin = open(0, closefd=False)
        try:
            ret = c.process_command(st["cmd"])
            res = "exit" if ret is False else "ok"
        except SystemExit as e:
            res = f"SystemExit:{e.code}"
        except Exception as e:  # recorded so a Go port can see the official crash too
            res = f"exception:{type(e).__name__}"
        sys.stdout.flush(); sys.stderr.flush()
        sys.stdout.write(MARK + "RESULT " + res + "\n"); sys.stdout.flush()

def main():
    if sys.argv[1] == "--driver":
        return driver(sys.argv[2], sys.argv[3])
    src, suite_path, out_path = sys.argv[1:4]
    global NET_ISOLATE
    NET_ISOLATE = _net_isolate()
    src = os.path.abspath(src)
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    suite = json.load(open(suite_path))
    out = []
    for case in suite["cases"]:
        with tempfile.TemporaryDirectory() as tmp:
            home = os.path.join(tmp, "u"); hh = os.path.join(home, ".hermes"); wd = os.path.join(tmp, "w")
            os.makedirs(hh); os.makedirs(wd)
            base = {"config.yaml": "model:\n  default: mock-model\n  provider: custom\n  base_url: http://127.0.0.1:9/v1\n"}
            for rel, text in {**base, **case.get("files", {})}.items():
                if text is None:
                    continue
                p = os.path.join(hh, rel); os.makedirs(os.path.dirname(p), exist_ok=True)
                open(p, "w", encoding="utf-8").write(text)
            env = {"PATH": os.environ["PATH"], "HOME": home, "HERMES_HOME": hh, "TZ": "UTC", "LANG": "C.UTF-8",
                   "NO_COLOR": "1", "PYTHONDONTWRITEBYTECODE": "1", "TERM": "dumb", "COLUMNS": "100", "ORACLE_CWD": wd,
                   "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.invalid",
                   "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.invalid",
                   "GIT_AUTHOR_DATE": "2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE": "2026-01-01T00:00:00Z"}
            env.update({k: v.replace("<TMP>", tmp) for k, v in case.get("env", {}).items()})
            for line in case.get("setup", []):
                subprocess.run(["sh", "-c", line.replace("<TMP>", tmp)], cwd=wd, check=True, env=env)
            p = subprocess.run(NET_ISOLATE + [sys.executable, os.path.abspath(__file__), "--driver", src, json.dumps(case["steps"])],
                               capture_output=True, text=True, env=env, cwd=wd, timeout=300, stdin=subprocess.DEVNULL)
            text = ANSI.sub("", p.stdout).replace(home, "<HOME>").replace(tmp, "<TMP>")
            for pat in case.get("scrub", []):
                text = re.sub(pat, "<SCRUB>", text)
            chunks = text.split(MARK + "\n")[1:]
            steps = []
            for st, chunk in zip(case["steps"], chunks):
                body, _, tail = chunk.rpartition(MARK + "RESULT ")
                steps.append({"cmd": st["cmd"], "stdin": st.get("stdin"), "stdout": body, "result": tail.strip()})
            if len(steps) != len(case["steps"]):
                print(f"[{case['name']}] driver died: {p.stderr[-800:]}", file=sys.stderr)
            files = {}
            for rel in case.get("watch", []):
                fp = os.path.join(hh, rel)
                text = open(fp, encoding="utf-8").read().replace(home, "<HOME>") if os.path.exists(fp) else None
                for pat in case.get("scrub", []):
                    text = re.sub(pat, "<SCRUB>", text) if text is not None else None
                files[rel] = None if text is None else {"text": text, "mode": oct(os.stat(fp).st_mode & 0o777)}
            out.append({"name": case["name"], "files": case.get("files", {}), "setup": case.get("setup", []),
                        "env": case.get("env", {}), "watch": case.get("watch", []), "steps": steps, "final": files})
    json.dump(out, open(out_path, "w"), indent=1, ensure_ascii=False)
    print(len(out), "cases ->", out_path)

main()
