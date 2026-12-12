"""Offline official model assignments and MoA validation for an isolated dashboard."""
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
    raise OSError("offline model assignment")


def capture(root):
    from fastapi import HTTPException
    from hermes_cli.web_models import ModelAssignment, MoaConfigPayload
    from hermes_cli.web_routers import models
    from hermes_cli import inventory
    preset={"reference_models":[{"provider":"openai-api","model":"gpt-4o"}],"aggregator":{"provider":"anthropic","model":"claude-sonnet-4-5"}}
    invalid={"reference_models":[{"provider":"openai-api"}],"aggregator":{"provider":"moa","model":"loop"}}
    out=[]
    def assign(**kwargs):
        return {"scope":"auxiliary","task":"vision","provider":"openai-api","model":"gpt-4o",**kwargs}
    with patch.object(models,"_dashboard_code_skew_guard",lambda:None),patch.object(inventory,"_prewarm_pricing_async",lambda *a,**kw:None):
        for suffix,body in [
            ("set",assign(scope="invalid")),("set",assign(task="bogus")),
            ("set",assign(provider="")),("set",assign(scope="main",model="")),
            ("set",assign(reasoning_effort="invalid")),("set",assign(reasoning_effort="high")),
            ("set",assign(reasoning_effort=None)),("set",assign(reasoning_effort="off")),
            ("set",assign(provider="custom",base_url="http://127.0.0.1:12222/v1",model="fixture",api_key="TESTONLY-aux-key")),
            ("set",assign(provider="anthropic",model="claude-sonnet-4-5")),
            ("set",assign(task="")),("set",assign(task="__reset__")),
            ("set",assign(scope="main",provider="custom",base_url="http://127.0.0.1:12222/v1",model="fixture",api_key="TESTONLY-main-key",confirm_expensive_model=True)),
            ("set",assign(scope="main",provider="openai-api",model="gpt-4o",confirm_expensive_model=True)),
            ("set",assign(scope="main",provider="openrouter",model="anthropic/claude-opus-4.8")),
            ("moa",{}),("moa",invalid),("moa",preset),
            ("moa",{"default_preset":"fast","active_preset":"full","presets":{"fast":preset,"full":{**preset,"reference_timeout":77,"enabled":False}}}),
            ("moa",{"default_preset":"fast","presets":{"fast":preset}}),
        ]:
            status=200
            try:
                reply=asyncio.run(models.set_model_assignment(ModelAssignment(**body))) if suffix=="set" else models.set_moa_models(MoaConfigPayload(**body))
            except HTTPException as e:
                status=e.status_code;reply={"detail":e.detail}
            assert "TESTONLY" not in json.dumps(reply)
            out.append(dict(suffix=suffix,status=status,body=body,reply=reply))
    return out


if __name__=="__main__":
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as home:
        root=Path(home,".hermes")
        root.mkdir()
        with patch.dict(os.environ, {"HOME":home,"HERMES_HOME":str(root),"NO_COLOR":"1","TERM":"dumb"},clear=True):
            with patch.object(socket.socket,"connect",blocked),patch("socket.getaddrinfo",blocked),patch("subprocess.Popen",blocked):
                with redirect_stdout(sys.stderr):
                    result=capture(root)
                print(json.dumps(result,ensure_ascii=False,indent=2).replace(home,"$HOME"))
