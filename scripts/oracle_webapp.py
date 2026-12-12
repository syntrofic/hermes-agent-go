"""Record offline launch behavior and the pinned renderer's handoff scripts.

Run with HERMES_SRC pointing at v0.23.6 and its interpreter. No browser,
network, gateway, user settings, or package installer are used.
"""
import ast
import contextlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory
from types import SimpleNamespace
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
SRC = Path(os.environ["HERMES_SRC"]).resolve()
REV = "a6d60eda2aa6d0bf59189a79647ca8e35600a141"


def scripts():
    source = subprocess.check_output(
        ["git", "-C", str(SRC), "show", REV + ":hermes_cli/web_routers/webapp.py"]
    )
    names = {"_LAUNCH_SCRIPT": "launch.js", "_WINDOW_SCRIPT": "window.js"}
    for node in ast.parse(source).body:
        if isinstance(node, ast.Assign) and isinstance(node.targets[0], ast.Name):
            name = node.targets[0].id
            if name in names:
                script = ast.literal_eval(node.value).replace("__BASE_PATH__", '""')
                (ROOT / "internal/webapp" / names.pop(name)).write_text(script)
    assert not names


def fixtures():
    sys.path.insert(0, str(SRC))
    rows = []
    with TemporaryDirectory() as tmp, patch.dict(os.environ, {
        "HOME": tmp, "HERMES_HOME": tmp, "HERMES_WEBAPP_DIST": str(Path(tmp) / "dist"),
    }), patch("socket.socket.connect", side_effect=AssertionError("no network")), \
         patch("subprocess.Popen", side_effect=AssertionError("no processes")):
        from hermes_cli import webapp_launcher as app
        dist = Path(tmp, "dist")
        dist.mkdir()
        cases = [
            ([], "", False), (["--status"], "", False),
            (["--build-only"], "", False), (["--skip-build"], "enabled: true", False),
            (["--build-only"], "", True), (["--force-build"], "enabled: true", True),
            (["--status"], "enabled: true", True), (["--no-open"], "enabled: 'true'", True),
            (["--status"], "enabled: true\n  port: 65536", True),
            (["--status"], "enabled: true\n  host: not-an-ip", True),
            (["--status"], "enabled: true\n  public_url: ftp://bad.example", True),
            (["--sign-out"], "", True),
        ]
        with patch.object(app, "_control", side_effect=app.GatewayUnreachable("offline")), \
                patch.object(app, "_gateway_state", return_value="absent"), \
                patch.object(app, "_ensure", side_effect=AssertionError("no gateway")), \
                patch.object(app, "_open", side_effect=AssertionError("no browser")):
            for argv, settings, built in cases:
                config = ("webapp:\n  " + settings + "\n") if settings else "{}\n"
                Path(tmp, "config.yaml").write_text(config)
                if built:
                    (dist / "index.html").write_text("<html><head></head></html>")
                args = SimpleNamespace(**{
                    key: "--" + key.replace("_", "-") in argv
                    for key in ("status", "sign_out", "no_open", "build_only", "force_build", "skip_build")
                })
                output = io.StringIO()
                with contextlib.redirect_stdout(output):
                    code = app.cmd_webapp(args)
                rows.append(dict(args=argv, config=config, built=built, code=code,
                                 stdout=output.getvalue().replace(tmp, "<HOME>")))
    (ROOT / "testdata/golden/oracle/webapp.json").write_text(
        json.dumps(rows, indent=2, ensure_ascii=False) + "\n")


if __name__ == "__main__":
    scripts()
    fixtures()
