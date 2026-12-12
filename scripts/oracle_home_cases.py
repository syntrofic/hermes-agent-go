#!/usr/bin/env python3
"""Record official v0.23.6 CLI behavior on throwaway homes as goldens (generic harness).

A suite is a JSON file: {"cases": [{"name", "files": {relpath: text}, "steps": [{"argv", "stdin"}],
"watch": [relpath, ...]}]}. Each case gets HOME=<tmp>/u and HERMES_HOME=<tmp>/u/.hermes, writes
`files` under HERMES_HOME, runs each step with the official CLI, and records stdout (tmp path
replaced by <HOME>), exit code, and the watched files after each step (YAML parsed to data;
missing = null). Optional step keys for long-running poll loops: interrupt_wait_for (stdout/stderr
substring), interrupt_sql (SQLite statements against HERMES_HOME/kanban.db after the wait),
interrupt_after (seconds to sleep before SIGINT). Pair with env HERMES_KANBAN_MAX_POLL_TICKS for
Go replay. Usage: oracle/venv/bin/python scripts/oracle_home_cases.py <src-hermes> <suite.json> <out.json>
"""
import glob, hashlib, json, os, re, shutil, sqlite3, subprocess, sys, tarfile, tempfile, time
from contextlib import ExitStack
from functools import partial
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
import threading
from ruamel.yaml import YAML
_Y = YAML(typ="safe", pure=True)

SRC, SUITE, OUT = sys.argv[1:4]
HERMES = os.path.join(os.path.dirname(sys.executable), "hermes")
suite = json.load(open(SUITE))
REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

def _content(b):
    try:
        return b.decode("utf-8")
    except UnicodeDecodeError:
        return "sha256:" + hashlib.sha256(b).hexdigest()

def watched(hh, rel):
    if rel.startswith("tar:"):  # "tar:<glob>": members [name, type, mode, linkname, content] of the one match
        hits = sorted(glob.glob(os.path.join(hh, rel[4:])))
        if len(hits) != 1:
            return len(hits) or None
        with tarfile.open(hits[0], "r:gz") as tf:
            return [[m.name, m.type.decode(), oct(m.mode), m.linkname,
                     _content(tf.extractfile(m).read()) if m.isfile() else None] for m in tf.getmembers()]
    if rel.startswith("tree:"):  # "tree:<relpath>": recursive [path, kind, mode, content|linkname]
        root = os.path.join(hh, rel[5:])
        if not os.path.lexists(root):
            return None
        rows = []
        for dp, dns, fns in os.walk(root):
            dns.sort()
            for n in sorted(dns + fns):
                p = os.path.join(dp, n)
                r = os.path.relpath(p, root)
                st = os.lstat(p)
                if os.path.islink(p):
                    rows.append([r, "l", None, os.readlink(p)])
                elif os.path.isdir(p):
                    rows.append([r, "d", oct(st.st_mode & 0o777), None])
                else:
                    rows.append([r, "f", oct(st.st_mode & 0o777), _content(open(p, "rb").read())])
        return sorted(rows)
    if rel.startswith("sql:"):  # "sql:<relpath>|<query>": rows as lists, null when the file is missing
        path, query = rel[4:].split("|", 1)
        if not os.path.exists(os.path.join(hh, path)):
            return None
        c = sqlite3.connect(os.path.join(hh, path))
        rows = [list(r) for r in c.execute(query)]
        c.close()
        return rows
    if rel.startswith("jsonmask:"):  # "jsonmask:<relpath>|<key-regex>": JSON with matching keys' values masked
        path, keyre = rel[9:].split("|", 1)
        p = os.path.join(hh, path)
        if not os.path.exists(p):
            return None
        def mask(v):
            if isinstance(v, dict):
                return {k: ("<MASK>" if re.fullmatch(keyre, k) else mask(x)) for k, x in v.items()}
            if isinstance(v, list):
                return [mask(x) for x in v]
            return v
        try:
            data = mask(json.load(open(p, encoding="utf-8")))
        except ValueError:
            data = open(p, encoding="utf-8").read()
        return {"json": data, "mode": oct(os.stat(p).st_mode & 0o777)}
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

def _tmp_masked(v, tmp):
    """Watched values with the case temp dir spelled <TMP> (files that record absolute paths)."""
    if isinstance(v, str):
        return v.replace(tmp, "<TMP>")
    if isinstance(v, list):
        return [_tmp_masked(x, tmp) for x in v]
    if isinstance(v, dict):
        return {_tmp_masked(k, tmp): _tmp_masked(x, tmp) for k, x in v.items()}
    return v

def scrubbed(text, patterns):
    for pat in patterns:
        text = re.sub(pat, "<SCRUB>", text)
    return text

out = []
for case in suite["cases"]:
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as services:
        home = os.path.join(tmp, "u")
        hh = os.path.join(home, ".hermes")
        os.makedirs(hh)
        for rel, text in case.get("files", {}).items():
            p = os.path.join(hh, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            open(p, "w", encoding="utf-8").write(text)
        for rel, src in case.get("copy", {}).items():  # repo-relative fixture files (e.g. a state.db)
            p = os.path.join(hh, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            shutil.copyfile(os.path.join(REPO, src), p)
        for rel, stmts in case.get("sql", {}).items():
            p = os.path.join(hh, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            c = sqlite3.connect(p)
            for q in stmts:
                c.execute(q)
            c.commit()
            c.close()
        skill_addr = "<SKILL_HTTP>"
        for cmd in case.get("setup", []):  # shell lines run in HERMES_HOME before the steps
            if cmd == "@serve-skills":
                handler = partial(SimpleHTTPRequestHandler, directory=os.path.join(tmp, "serve"))
                server = services.enter_context(ThreadingHTTPServer(("127.0.0.1", 0), handler))
                threading.Thread(target=server.serve_forever, daemon=True).start()
                services.callback(server.shutdown)
                skill_addr = "127.0.0.1:" + str(server.server_port)
                continue
            if cmd == "@serve-mcp-device":
                port_file = os.path.join(tmp, "base.txt")
                child = services.enter_context(subprocess.Popen(
                    [sys.executable, "fixtures/mcp_oauth_device_mock.py", port_file], cwd=hh,
                    env={"PATH": os.environ["PATH"], "HOME": home, "HERMES_HOME": hh}))
                services.callback(child.terminate)
                for _ in range(500):
                    if child.poll() is not None:
                        raise RuntimeError("MCP fixture exited")
                    if os.path.exists(port_file) and os.path.getsize(port_file):
                        break
                    time.sleep(0.02)
                else:
                    raise TimeoutError("MCP fixture did not start")
                continue
            subprocess.run(["sh", "-c", cmd.replace("<TMP>", tmp)], cwd=hh, check=True, env={"PATH": os.environ["PATH"], "HOME": home,
                           "HERMES_HOME": hh, "TZ": "UTC", "LANG": "C.UTF-8"})
        scrub = case.get("scrub", [])
        steps = []
        for st in case["steps"]:
            env = {"PATH": os.environ["PATH"], "HOME": home, "HERMES_HOME": hh, "TZ": "UTC",
                   "LANG": "C.UTF-8", "NO_COLOR": "1", "TERM": "dumb", "COLUMNS": "100"}
            env.update(st.get("env", {}))
            argv = [a.replace("<TMP>", tmp).replace("<SKILL_HTTP>", skill_addr) for a in st["argv"]]
            interrupt_after = st.get("interrupt_after")
            wait_for = st.get("interrupt_wait_for")  # substring on stdout before arming interrupt
            if interrupt_after is not None:
                import signal as _signal, selectors, threading
                proc = subprocess.Popen([HERMES, *argv], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                       stderr=subprocess.PIPE, text=True, env=env, cwd=tmp, bufsize=1)
                out_chunks, err_chunks = [], []
                def _pump(stream, sink):
                    try:
                        for line in iter(stream.readline, ""):
                            sink.append(line)
                    finally:
                        try: stream.close()
                        except Exception: pass
                t_out = threading.Thread(target=_pump, args=(proc.stdout, out_chunks), daemon=True)
                t_err = threading.Thread(target=_pump, args=(proc.stderr, err_chunks), daemon=True)
                t_out.start(); t_err.start()
                deadline = time.time() + 60
                ready = wait_for is None
                while time.time() < deadline and proc.poll() is None:
                    # Match stdout or stderr (daemon --force banner is on stderr).
                    combined = "".join(out_chunks) + "".join(err_chunks)
                    if not ready and wait_for and wait_for in combined:
                        ready = True
                        for q in st.get("interrupt_sql") or []:
                            dbp = os.path.join(hh, "kanban.db")
                            c = sqlite3.connect(dbp)
                            c.execute(q)
                            c.commit(); c.close()
                        time.sleep(float(interrupt_after))
                        break
                    if ready and wait_for is None:
                        for q in st.get("interrupt_sql") or []:
                            dbp = os.path.join(hh, "kanban.db")
                            c = sqlite3.connect(dbp)
                            c.execute(q)
                            c.commit(); c.close()
                        time.sleep(float(interrupt_after))
                        break
                    time.sleep(0.05)
                if proc.poll() is None:
                    proc.send_signal(_signal.SIGINT)
                try:
                    proc.wait(timeout=30)
                except Exception:
                    proc.kill(); proc.wait()
                t_out.join(timeout=2); t_err.join(timeout=2)
                class _P: pass
                p = _P(); p.returncode = proc.returncode
                p.stdout = "".join(out_chunks); p.stderr = "".join(err_chunks)
            else:
                p = subprocess.run([HERMES, *argv], input=st.get("stdin", ""), capture_output=True,
                                   text=True, env=env, cwd=tmp, timeout=120)
            rec = {"argv": st["argv"], "stdin": st.get("stdin", ""), "env": st.get("env", {}),
                   "interrupt_after": interrupt_after, "interrupt_wait_for": wait_for, "interrupt_sql": st.get("interrupt_sql") or [],
                   "exit": p.returncode,
                   "stdout": scrubbed(p.stdout.replace(skill_addr, "<SKILL_HTTP>").replace(home, "<HOME>").replace(tmp, "<TMP>"), scrub),
                   "files": _tmp_masked({rel: watched(hh, rel) for rel in case.get("watch", [])}, tmp)}
            if case.get("stderr"):  # opt-in: compare stderr too
                rec["stderr"] = scrubbed(p.stderr.replace(home, "<HOME>").replace(tmp, "<TMP>"), scrub)
            if skill_addr != "<SKILL_HTTP>":
                rec["files"] = json.loads(json.dumps(rec["files"]).replace(skill_addr, "<SKILL_HTTP>"))
            steps.append(rec)
            if p.stderr.strip():
                print(f"[{case['name']}] stderr: {p.stderr.strip()[:200]}", file=sys.stderr)
        out.append({"name": case["name"], "files": case.get("files", {}), "sql": case.get("sql", {}),
                    "scrub": case.get("scrub", []), "setup": case.get("setup", []), "copy": case.get("copy", {}), "stderr": bool(case.get("stderr")), "watch": case.get("watch", []), "steps": steps})
json.dump(out, open(OUT, "w"), indent=1, ensure_ascii=False)
print(len(out), "cases ->", OUT)
