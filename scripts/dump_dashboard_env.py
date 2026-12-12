"""Export credential-free dashboard metadata and fake-profile lifecycle fixtures."""
import asyncio
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("dashboard fixtures must stay offline")


async def capture(root, catalog):
    from fastapi import HTTPException
    from hermes_cli.web_models import EnvVarUpdate, EnvVarDelete, EnvVarReveal
    from hermes_cli.web_routers import config_env
    from hermes_cli.auth_plugin_providers import canonical_registry_rows

    home = Path(root, ".hermes")
    home.mkdir(exist_ok=True)
    if catalog:
        rows = config_env._get_env_vars_sync()
        assert not any(r["is_set"] or r["redacted_value"] for r in rows.values())
        providers = {}
        for name, cfg in canonical_registry_rows():
            for var in cfg.api_key_env_vars or ():
                providers.setdefault(var, []).append(name)
        return {"rows":rows, "channels":sorted(config_env._channel_managed_env_keys()), "providers":providers}

    seed = "TESTONLY_HERMES=TESTONLY-previous\nTESTONLY_SECOND=short\n"
    config = """model: {api_key: TESTONLY-previous}
auxiliary:
  vision: {api_key: TESTONLY-previous}
  helper: {api_key: TESTONLY-different}
providers:
  local: {api: https://host.invalid/v1, api_key: TESTONLY-previous}
custom_providers:
  - name: alternate
    api_key: TESTONLY-previous
"""
    (home / ".env").write_text(seed)
    (home / "config.yaml").write_text(config)
    cases = []
    for method, key, value in [
        ("GET", "TESTONLY_HERMES", None),
        ("GET", "TESTONLY_SECOND", None),
        ("POST", "TESTONLY_HERMES", None),
        ("POST", "TESTONLY_MISSING", None),
        ("PUT", "TESTONLY_HERMES", "***"),
        ("PUT", "TESTONLY_HERMES", "«redacted:***»"),
        ("PUT", "TESTONLY_HERMES", "TEST...ONLY"),
        ("PUT", "TESTONLY_HERMES", "TESTONLY-replacement"),
        ("GET", "TESTONLY_HERMES", None),
        ("DELETE", "TESTONLY_HERMES", None),
        ("DELETE", "TESTONLY_HERMES", None),
        ("PUT", "TESTONLY_HERMES", "TESTONLY-new"),
        ("POST", "TESTONLY_HERMES", None),
        ("PUT", "OPENAI_API_KEY", "TESTONLY-api-value"),
        ("DELETE", "OPENAI_API_KEY", None),
    ]:
        body = {"key":key}
        if value is not None:
            body["value"] = value
        case = dict(method=method, body=body, status=200)
        try:
            if method == "GET":
                result = (await config_env.get_env_vars())[key]
            elif method == "POST":
                with patch.object(config_env,"_require_token",lambda *a: None):
                    result = await config_env.reveal_env_var(EnvVarReveal(**body),None)
            elif method == "PUT":
                result = await config_env.set_env_var(EnvVarUpdate(**body))
            else:
                result = await config_env.remove_env_var(EnvVarDelete(**body))
        except HTTPException as exc:
            case["status"] = exc.status_code
            result = {"detail":exc.detail}
        case["response"] = result
        cases.append(case)
    return dict(seed=seed, config=config,cases=cases)


if __name__ == "__main__":
    sys.path.insert(0, sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME": root, "HERMES_HOME": root + "/.hermes",
                                      "NO_COLOR": "1", "TERM": "dumb"}, clear=True):
            with patch.object(socket.socket, "connect", blocked):
                catalog = "--catalog" in sys.argv
                print(json.dumps(asyncio.run(capture(root, catalog)), indent=None if catalog else 2, ensure_ascii=False))
