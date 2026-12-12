"""Capture the built-in dashboard identity and public provider responses offline."""
import asyncio
import json
import os
import socket
import sys
import tempfile
from types import SimpleNamespace
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("no network in dashboard fixture generation")


async def capture():
    from fastapi import HTTPException
    from hermes_cli.dashboard_auth import routes

    request = SimpleNamespace(state=SimpleNamespace(), app=SimpleNamespace(
        state=SimpleNamespace(auth_required=False)))
    result = {}
    with patch.object(routes, "list_session_providers", return_value=[]):
        response = await routes.api_auth_providers(request)
        result["providers"] = [response.status_code, json.loads(response.body)]
    stub = SimpleNamespace(_has_valid_session_token=lambda r: True)
    with patch.dict(sys.modules, {"hermes_cli.web_server": stub}):
        result["me"] = [200, await routes.api_auth_me(request)]
        try:
            await routes.api_auth_ws_ticket(request)
        except HTTPException as err:
            result["ws-ticket"] = [err.status_code, {"detail": err.detail}]
    return result


if __name__ == "__main__":
    sys.path.insert(0, sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME": root, "HERMES_HOME": root + "/.hermes",
                                      "NO_COLOR": "1", "TERM": "dumb"}, clear=True):
            with patch.object(socket.socket, "connect", blocked):
                print(json.dumps(asyncio.run(capture()), indent=2))
