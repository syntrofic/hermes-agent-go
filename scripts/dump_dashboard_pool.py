"""Fixture the stock dashboard pool with fake manual and env credentials only."""
import asyncio
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("fixture cannot issue network requests")


async def capture(root):
    from fastapi import HTTPException
    from hermes_cli.web_models import CredentialPoolAdd, EnvVarUpdate
    from hermes_cli.web_routers import ops, config_env
    cases=[]
    for method,body in [
        ("GET",None),
        ("POST",{"provider":"","api_key":"TESTONLY"}),
        ("POST",{"provider":" OPENAI-API ","api_key":"TESTONLY-first"}),
        ("GET",None),
        ("POST",{"provider":"openai-api","api_key":"TESTONLY-next","label":"secondary"}),
        ("GET",None),
        ("DELETE",["OpenAI-API",5]),
        ("DELETE",["openai-api",1]),
        ("GET",None),
        ("DELETE",["openai-api",1]),
        ("GET",None),
        ("ENV",{"key":"OPENAI_API_KEY","value":"TESTONLY-one-more"}),
        ("GET",None),
        ("DELETE",["openai-api",1]),
        ("GET",None),
    ]:
        case=dict(method=method,body=body,status=200)
        try:
            if method=="GET":
                result=await ops.list_credential_pool()
                for owner in result["providers"]:
                    for entry in owner["entries"]:
                        entry["id"]="<id>"
            elif method=="POST":
                result=await ops.add_credential_pool_entry(CredentialPoolAdd(**body))
            elif method=="ENV":
                result=await config_env.set_env_var(EnvVarUpdate(**body))
            else:
                result=await ops.remove_credential_pool_entry(*body)
        except HTTPException as exc:
            case["status"]=exc.status_code
            result={"detail":exc.detail}
        case["response"]=result
        cases.append(case)
    return cases


if __name__=="__main__":
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME":root,"HERMES_HOME":root+"/.hermes","NO_COLOR":"1","TERM":"dumb"},clear=True):
            Path(root,".hermes").mkdir()
            with patch.object(socket.socket,"connect",blocked),patch("subprocess.Popen",blocked):
                print(json.dumps(asyncio.run(capture(root)),indent=2))
