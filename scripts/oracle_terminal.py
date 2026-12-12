"""Capture local process tools using the pinned Hermes v0.23.6 interpreter.

Usage: <oracle>/bin/python scripts/oracle_terminal.py ../src-hermes testdata/golden/oracle/terminal_background.json
"""
import ast
import json
import os
from pathlib import Path
import sys
import tempfile
import time
from unittest.mock import patch


def record():
    from tools.terminal_tool import _handle_terminal
    from tools.process_manage_tool import _handle_process
    from tools.terminal_tool_guards import _foreground_background_guidance
    from terminal_backends.process_registry import process_registry

    cases = []

    def scenario(spawn, actions=(), *, finite=False, ready=False):
        steps = []
        sid = None

        def save(name, args, result):
            output = result.copy()
            if sid and output.get("session_id") == sid:
                output["session_id"] = "<ID>"
            if "pid" in output:
                assert isinstance(output["pid"], int) and output["pid"] > 0
                output["pid"] = "<PID>"
            output.pop("uptime_seconds", None)
            steps.append({"tool": name, "args": args, "result": output})

        try:
            if spawn:
                with patch("gateway.session_context.async_delivery_supported", return_value=not finite):
                    result = json.loads(_handle_terminal(spawn))
                sid = result.get("session_id")
                save("terminal", spawn, result)
                if ready:
                    deadline = time.monotonic() + 10
                    while "ready" not in process_registry.poll(sid)["output_preview"]:
                        if time.monotonic() >= deadline:
                            raise RuntimeError(f"PTY not ready: {result}")
                        time.sleep(0.02)
            for action in actions:
                args = {"action": action} if isinstance(action, str) else action.copy()
                if sid:
                    args["session_id"] = "<ID>"
                request = {k: sid if v == "<ID>" else v for k, v in args.items()}
                reply = json.loads(_handle_process(request))
                if reply.get("status") == "timeout":
                    raise RuntimeError(reply)
                save("process_manage", args, reply)
        finally:
            if sid:
                process_registry.kill_process(sid)
        cases.append({"finite": finite, "ready": ready, "steps": steps})

    wait = {"action": "wait", "timeout": 10}
    for args in [
        {"code": "print(1)"}, {"command": "true", "pty": True},
        {"command": "true", "notify": True}, {"command": "true", "heartbeat": -1},
        {"command": "true", "persist_on_release": True}, {"command": "true", "timeout": 0},
        {"command": "true & echo ok", "timeout": 900}, {"command": "nohup true", "timeout": 900},
    ]:
        scenario(args)
    scenario(None, ["poll", "handoff", "invalid", {"action":"handoff", "session_id":"proc_x"},
                    {"action":"submit", "session_id":123}, {"action":"poll", "session_id":"proc_nope"}])
    scenario({"command": "printf 'one\\ntwo\\n三\\n'; exit 4", "background": True}, [
        wait, "poll", {"action": "log", "limit": 2}, {"action": "log", "offset": 0, "limit": 1},
        {"action": "wait", "timeout": 0}, "write", "kill"])
    scenario({"command": "printf promoted", "timeout": 9999}, [wait])
    scenario({"command": "printf finite", "timeout": 900}, [wait], finite=True)
    scenario({"command": "printf amp &"}, [wait])
    scenario({"command": "printf ready", "background": True, "notify":["ready"]}, [wait])
    scenario({"command": "printf heartbeat", "background": True, "heartbeat":1}, [wait])
    scenario({"command": "sleep 30", "background": True, "persist_on_release": True},
             ["write","submit","close","kill"])
    scenario({"command": "stty -echo; printf ready; read -r line && printf 'got=%s\\n' \"$line\"; if ! read -r next; then echo eof; fi",
              "background": True, "pty": True},
             [{"action":"write","data":"ab"},{"action":"submit","data":"字"},"close",wait,"submit"],ready=True)

    # Reuse the pinned command-position corpus without executing any of it.
    tree = ast.parse((src / "tests/tools/test_terminal_guard_command_position.py").read_text())
    guards = []
    for node in tree.body:
        if isinstance(node,ast.Assign) and node.targets[0].id in ("FALSE_POSITIVES","TRUE_POSITIVES"):
            for elem in node.value.elts:
                if isinstance(elem,ast.Constant):
                    guards.append([elem.value,_foreground_background_guidance(elem.value)])
    return {"cases":cases,"guards":guards}


if __name__ == "__main__":
    src, dest = [Path(x).resolve() for x in sys.argv[1:]]
    sys.path.insert(0,str(src))
    with tempfile.TemporaryDirectory() as tmp:
        os.chdir(tmp)
        os.environ.clear()
        os.environ.update(HOME=tmp, HERMES_HOME=tmp+"/hh", TERMINAL_CWD=tmp, TERMINAL_ENV="local",
                          PATH="/usr/bin:/bin:/usr/sbin:/sbin", SHELL="/bin/bash", LANG="en_US.UTF-8",
                          HERMES_BYPASS_AGENT_UPDATE="1", NO_COLOR="1")
        os.mkdir(tmp+"/hh",0o700)
        data = record()
        dest.write_text(json.dumps(data, indent=2, ensure_ascii=False)+"\n")
