"""Pinned official memory routes, run with fake plugins and a disposable profile."""
import asyncio
from contextlib import redirect_stdout
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise OSError("offline memory fixtures")


class Fixture:
    def get_config_schema(self):
        return [
            {"key": "access_key", "secret": True, "required": True, "env_var": "TESTONLY_MEMORY_KEY"},
            {"key": "limit", "minimum": 1, "maximum": 8, "default": 3, "step": 1},
            {"key": "sync", "default": False},
            {"key": "mode", "default": "local", "choices": ["local", "team"]},
            {"key": "team_id", "required": True, "when": {"mode": "team"}},
            {"key": "weight", "default": 0.25},
        ]


def capture(root):
    from fastapi import HTTPException
    from hermes_cli.web_models import MemoryProviderSelect, MemoryReset, MemoryProviderSetupRequest, MemoryProviderConfigUpdate
    from hermes_cli.web_routers import ops, memory_providers as mp
    from hermes_cli import memory_oauth as oauth
    from plugins import memory

    (root/"config.yaml").write_text("memory:\n  provider: stale\n")
    (root/"memories").mkdir()
    for name in ("MEMORY.md", "USER.md"):
        (root/"memories"/name).write_text("测试 / " + name)
    rows = []

    def call(method, path, body=None):
        status = 200
        name = path.split("/")[2] if path.startswith("/providers/") else ""
        surface = "declared" if "?" in path else None
        if not path:
            req = ops.get_memory_status()
        elif path == "/provider":
            req = ops.set_memory_provider(MemoryProviderSelect(**body))
        elif path == "/reset":
            req = ops.reset_memory(MemoryReset(**body))
        elif path.endswith("/setup"):
            req = mp.setup_memory_provider(name, MemoryProviderSetupRequest(**body))
        elif path.endswith("/oauth/status"):
            req = oauth.memory_oauth_status(name)
        elif path.endswith("/oauth/start"):
            req = oauth.start_memory_oauth(name)
        elif method == "GET":
            req = mp.get_memory_provider_config(name, surface)
        else:
            req = mp.update_memory_provider_config(name, MemoryProviderConfigUpdate(**body), surface)
        try:
            reply = asyncio.run(req)
        except HTTPException as exc:
            reply, status = {"detail": exc.detail}, exc.status_code
        assert "TESTONLY" not in json.dumps(reply)
        rows.append({"method": method, "path": path, "body": body, "status": status, "reply": reply})

    def load(name, **kwargs):
        return Fixture() if name == "fixture" else None

    with patch.object(memory, "discover_memory_providers", lambda: [("fixture", "", True)]), \
            patch.object(memory, "load_memory_provider", load), \
            patch.object(mp, "_invalidate_plugins_hub_cache", lambda: None):
        call("GET", "")
        for name in ("stale", "nonexistent", "fixture", " BUILT-IN ", "default", "NONE"):
            call("PUT", "/provider", {"provider": name})
        for name in ("nonexistent", "fixture", "bad.name"):
            call("GET", f"/providers/{name}/config")
            call("GET", f"/providers/{name}/config?surface=declared")
            call("PUT", f"/providers/{name}/config?surface=declared", {})
            call("POST", f"/providers/{name}/setup", {})
            call("GET", f"/providers/{name}/oauth/status")
            call("POST", f"/providers/{name}/oauth/start", {})
        route = "/providers/fixture/config"
        for values in ({"limit": 0}, {"limit": 10}, {"limit": 4.2}, {"weight": "NaN"}, {"mode":"unknown"}, {"sync":"never"}, {}):
            call("PUT", route, {"values": values})
        call("POST", "/providers/fixture/setup", {"values": {"mode":"team", "access_key":"TESTONLYfixture", "limit":"6", "sync":"on"}})
        call("GET", route)
        call("GET", "")
        call("PUT", route, {"values":{"team_id":" alpha ", "weight":"0.5", "access_key":"", "noise":123}})
        call("GET", route)
        call("GET", "")
        call("PUT", "/provider", {"provider":"fixture"})
        for body in ({"target": "bad"}, {"target":" USER "}, {}, {"target":"memory"}):
            call("POST", "/reset", body)
            call("GET", "")
    return rows


if __name__ == "__main__":
    sys.path.insert(0, sys.argv[1])
    with tempfile.TemporaryDirectory() as home:
        root = Path(home, ".hermes")
        root.mkdir()
        with patch.dict(os.environ, {"HOME": home, "HERMES_HOME": str(root), "NO_COLOR": "1", "TERM": "dumb"}, clear=True):
            with patch.object(socket.socket, "connect", blocked), patch("socket.getaddrinfo", blocked), patch("subprocess.Popen", blocked):
                with redirect_stdout(sys.stderr):
                    result = capture(root)
                print(json.dumps(result, ensure_ascii=False, indent=2).replace(home, "$HOME"))
