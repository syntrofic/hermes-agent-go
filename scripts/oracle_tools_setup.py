"""Dump the v0.23.6 built-in picker and offline setup CLI examples."""
import contextlib
from io import StringIO
import json
from pathlib import Path
import sys
import tomllib
from tempfile import TemporaryDirectory
from types import SimpleNamespace
from unittest.mock import patch


def record():
    from hermes_cli import tools_config as tc
    from hermes_cli import tools_config_post_setup as ps
    from hermes_cli.config import load_config

    cfg = load_config()
    features = SimpleNamespace(account_info=None, nous_auth_present=False)
    catalog = {k: {**cat, "providers": tc._visible_providers(cat, cfg, features=features)}
               for k, cat in tc.TOOL_CATEGORIES.items()}
    setup = {"categories": catalog, "hooks": ps._PYTHON_POST_SETUP_HOOKS,
             "keys": sorted(tc.valid_post_setup_keys())}
    extras = tomllib.loads((Path(sys.path[0]) / "pyproject.toml").read_text())["project"]["optional-dependencies"]
    for spec in setup["hooks"].values():
        spec["requirements"] = [s.split(";")[0].strip() for s in extras[spec["extra"]]]
    setup["stt"] = tc.STT_MODEL_CATALOG
    Path("internal/toolsets/tools_catalog.json").write_text(json.dumps(setup, ensure_ascii=False, indent=2) + "\n")
    examples = []
    for key in ["unknown", "lightpanda", "browserbase", "openai_codex"]:
        with contextlib.redirect_stdout(StringIO()) as buf, \
                patch("tools.browser_use_cli._find_cli", return_value=None), \
                patch("browser.lightpanda.find_lightpanda_binary", return_value=None), \
                patch.object(ps, "_codex_credentials_present", return_value=False), \
                patch("hermes_cli.setup.is_noninteractive", return_value=True):
            code = ps.run_post_setup_command(SimpleNamespace(post_setup_key=key))
        examples.append({"key": key, "output": buf.getvalue(), "code": code})
    with contextlib.redirect_stdout(StringIO()) as buf:
        tc.tools_command(SimpleNamespace(summary=True), config=cfg)
    Path("testdata/golden/oracle/tools_setup.json").write_text(json.dumps(
        {"post_setup": examples, "summary": buf.getvalue()}, ensure_ascii=False, indent=2) + "\n")


if __name__ == "__main__":
    sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
    with TemporaryDirectory() as home, patch.dict("os.environ", {"HOME": home, "HERMES_HOME": home, "PATH": "/usr/bin:/bin", "NO_COLOR": "1"}, clear=True), \
            patch("socket.socket.connect", side_effect=AssertionError("offline only")):
        record()
