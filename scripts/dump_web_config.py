"""Record Hermes' dashboard save behavior in a disposable profile, offline."""

import asyncio
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from unittest.mock import patch


def offline(*args, **kwargs):
    raise AssertionError("dashboard fixtures must stay offline")


async def capture(root):
    from fastapi import HTTPException
    from hermes_cli.web_models import ConfigUpdate, RawConfigUpdate
    from hermes_cli.web_routers import analytics, config_env
    from hermes_cli.config import read_raw_config

    profile = Path(root) / ".hermes"
    profile.mkdir(exist_ok=True)
    path = profile / "config.yaml"
    seed = """# untouched heading
model:
  provider: custom
  default: fixture-main
  context_length: 3072
  base_url: https://old.invalid/v1
  api_key: ${TESTONLY_DASHBOARD_CONFIG}
  api_mode: chat_completions
agent:
  personalities:
    demo: test
auxiliary:
  vision:
    provider: custom
    base_url: https://vision.invalid/v1
    key_env: TESTONLY_AUX
    api_key: ${TESTONLY_DASHBOARD_CONFIG}
delegation:
  provider: custom
  base_url: https://delegate.invalid/v1
  api_key: TESTONLY-inline
"""
    cases = [
        ("partial", {"agent": {"max_turns": 19}}),
        ("language", {"display": {"language": "en"}}),
        ("preserve", {"display": {"language": "en"}}),
        ("flat", {"model": "fixture-main", "_model_meta": {"foo": "virtual"}}),
        ("context", {"model_context_length": "16384"}),
        ("unset", {"model_context_length": 0}),
        ("route", {"model": {"provider": "anthropic"}}),
        ("endpoint", {"model": {"base_url": "https://else.invalid/v1"}}),
        ("origin", {"model": {"base_url": "https://OLD.invalid:443/different"}}),
        ("changed_key", {"model": {"base_url": "https://else.invalid/v1", "api_key": "TESTONLY-changed"}}),
        ("aux", {"auxiliary": {"vision": {"provider": "anthropic", "api_key": "TESTONLY-expanded"}}}),
        ("delegation", {"delegation": {"provider": "anthropic"}}),
        ("raw", "display:\n  language: fr\n"),
        ("raw_list", "- one\n- two\n"),
        ("raw_invalid", "model: [\n"),
        ("raw_empty", ""),
    ]
    out = []
    for name, incoming in cases:
        path.write_text(seed)
        raw = name.startswith("raw")
        body = {"yaml_text" if raw else "config": incoming}
        result = dict(name=name, body=body, status=200)
        try:
            if raw:
                result["response"] = await analytics.update_config_raw(RawConfigUpdate(**body))
            else:
                result["response"] = await config_env.update_config(
                    ConfigUpdate(**body), preserve_language=name == "preserve")
        except HTTPException as exc:
            result["status"] = exc.status_code
            result["response"] = {"detail": str(exc.detail).split(":")[0]}
        result["disk"] = read_raw_config()
        out.append(result)
    return {"seed": seed, "cases": out}


if __name__ == "__main__":
    sys.path.insert(0, sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME": root, "HERMES_HOME": root + "/.hermes",
                                      "NO_COLOR": "1", "TERM": "dumb",
                                      "TESTONLY_DASHBOARD_CONFIG": "TESTONLY-expanded"}, clear=True):
            with patch.object(socket.socket, "connect", offline):
                print(json.dumps(asyncio.run(capture(root)), indent=2))
