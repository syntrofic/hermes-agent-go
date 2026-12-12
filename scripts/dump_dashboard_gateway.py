"""Capture dashboard gateway request contracts, with processes and services mocked."""
import asyncio
from contextlib import ExitStack
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from types import SimpleNamespace
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("no network or actual process in fixture capture")


async def capture(root):
    from fastapi import HTTPException
    from hermes_cli.web_routers import actions, ops
    from hermes_cli import web_server_gateway as gateway
    from hermes_cli.gateway_migrate import ProfileGateway, MigrationPlan

    out = []
    proc = SimpleNamespace(pid=1947)
    argv = []
    def spawn(args, name):
        argv[:] = args
        return proc
    def restart(profile, interrupt=False):
        return spawn(gateway._gateway_subcommand(profile, "restart") + ["--interrupt"] * interrupt,"gateway-restart"), False
    with ExitStack() as scope:
        for mod,key,value in [
            (gateway, "multiplexed_profile_refusal", lambda *a: None),
            (gateway, "live_session_refusal", lambda *a: None),
            (gateway, "_spawn_hermes_action", spawn),
            (ops, "_spawn_hermes_action", spawn),
            (actions, "_spawn_gateway_restart", restart),
        ]:
            scope.enter_context(patch.object(mod,key,value))
        for target, handler in [
            ("start?profile=default", ops.start_gateway("default")),
            ("stop?profile=default", ops.stop_gateway("default")),
            ("stop?profile=default&interrupt=true", ops.stop_gateway("default", True)),
            ("restart?profile=default", actions.restart_gateway("default")),
            ("migrate", actions.gateway_migrate()),
        ]:
            result = await handler
            out.append(dict(target=target, args=list(argv), response=result))
    drains=[]
    for body in [{}, {"action":"DRAIN", "suppress_notification":True}, {"action":"invalid"},
                 {"action":"cancel"}, {"action":"cancel"}]:
        async def json_body():
            return body
        status=200
        try:
            result = await actions.gateway_drain(SimpleNamespace(json=json_body,state=SimpleNamespace()))
            result.pop("requested_at",None)
        except HTTPException as exc:
            status=exc.status_code
            result={"detail":exc.detail}
        drains.append(dict(body=body, status=status, response=result))
    plan=MigrationPlan(Path("/fixture"),[ProfileGateway("default",Path("/fixture")),
        ProfileGateway("office",Path("/fixture/profiles/office"),pid=1947,services=[("launchd",False)])],False,None)
    return dict(actions=out,drains=drains,plan=plan.to_dict())


if __name__=="__main__":
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME":root,"HERMES_HOME":root+"/.hermes","NO_COLOR":"1","TERM":"dumb"},clear=True):
            Path(root,".hermes").mkdir()
            with patch.object(socket.socket,"connect",blocked),patch("subprocess.Popen",blocked):
                print(json.dumps(asyncio.run(capture(root)),indent=2))
