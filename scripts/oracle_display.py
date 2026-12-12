"""Adapt the pinned Linux launcher and record a hardware-free status oracle."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
SRC = Path(os.environ["HERMES_SRC"]).resolve()
REV = "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
DEST = ROOT / "internal/botdesktop"


def source(name):
    return subprocess.check_output(["git", "-C", str(SRC), "show", REV + ":bots/desktop/" + name])


def generate():
    launcher = source("launcher.sh").decode()
    # Go owns idle checking. Never evaluate environment-provided commands,
    # touch stale X locks, or replace the user's active X11 session.
    start = launcher.index("# ---- idle self-stop:")
    end = launcher.index("# ---- private session bus", start)
    launcher = launcher[:start] + "# Idle checking is owned by the Go runtime.\n\n" + launcher[end:]
    start = launcher.index("# Stale lock files")
    end = launcher.index(': > "$XAUTHORITY"', start)
    launcher = launcher[:start] + '[[ ! -e "$HERMES_BD_SOCKET" && ! -e "$XAUTHORITY" ]] || exit 1\n' + launcher[end:]
    launcher = launcher.replace("set -euo pipefail", "set -euo pipefail\numask 077", 1)
    (DEST / "launcher.sh").write_text(launcher)
    (DEST / "wallpaper.png").write_bytes(source("wallpaper.png"))


def fixture():
    sys.path.insert(0, str(SRC))
    with tempfile.TemporaryDirectory() as home, patch.dict(os.environ, {
        "HOME": home, "HERMES_HOME": home, "TERMINAL_ENV": "local",
        "HERMES_DISABLE_LAZY_INSTALLS": "1",
    }), patch("socket.socket.connect", side_effect=AssertionError("no network")):
        from bots.desktop import runtime, lease
        with patch.object(runtime, "is_supported_host", return_value=False), \
                patch.object(runtime, "package_manager", return_value=None):
            status = runtime.status().as_dict()
            status["lease"] = lease.public_view(lease.get())
            status["lease"].pop("since")
            result = {"unsupported": status}
            try:
                runtime.start()
            except RuntimeError as e:
                result["error"] = str(e)
            held = lease.acquire("testonly-viewer", reason="fixture")
            result["holder"] = lease.public_view(held)
            result["holder"].pop("since")
            returned = lease.release("testonly-viewer")
            result["returned"] = lease.public_view(returned)
            result["returned"].pop("since")
            (ROOT / "testdata/golden/oracle/display.json").write_text(json.dumps(result, indent=2) + "\n")


if __name__ == "__main__":
    generate()
    fixture()
