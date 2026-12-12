"""Capture the upstream provider validation contract using only synthetic transports."""

import asyncio
import json
import os
import socket
import sys
import tempfile
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("fixtures run offline")


async def capture():
    import httpx
    from hermes_cli.web_models import CustomEndpointUpdate, EnvVarUpdate
    from hermes_cli.web_routers import config_env as api
    out=[]
    models={"data":["one",{"id":"two","canonical_model":"base","reasoning_effort":"high"}]}
    data={"name":"fixture","model":"one","base_url":"https://endpoint.invalid/v1","api_key":"TESTONLY-local"}
    for body,code,payload,transport in [
        ({**data,"base_url":""},200,None,200),(data,401,None,200),(data,503,None,200),
        (data,200,{},200),(data,200,[],200),(data,200,models,200),
        ({**data,"api_mode":"codex_responses"},200,models,404),
        ({**data,"api_mode":"anthropic_messages"},200,models,405),
        ({"key":"UNKNOWN","value":"TESTONLY"},200,None,200),
        ({"key":"UNKNOWN","value":""},200,None,200),
        ({"key":"OPENAI_BASE_URL","value":"https://endpoint.invalid/v1"},200,models,200),
        ({"key":"OPENAI_BASE_URL","value":"https://endpoint.invalid/v1"},404,None,200),
        ({"key":"OPENAI_API_KEY","value":"TESTONLY"},401,None,200),
        ({"key":"OPENROUTER_API_KEY","value":"TESTONLY"},429,None,200),
        ({"key":"GEMINI_API_KEY","value":"TESTONLY"},503,None,200),
    ]:
        custom = "key" not in body
        async def get(self, *a, **kw):
            return httpx.Response(code,json=payload)
        async def post(self, *a, **kw):
            return httpx.Response(transport,json={})
        with patch.object(httpx.AsyncClient,"get",get),patch.object(httpx.AsyncClient,"post",post),patch.object(api,"_require_token",lambda *a:None):
            if custom:
                actual=await api.validate_custom_endpoint(CustomEndpointUpdate(**body))
            else:
                actual=await api.validate_provider_credential(EnvVarUpdate(**body),None)
        out.append(dict(body=body,code=code,payload=payload,transport=transport,custom=custom,response=actual))
    return out


if __name__=="__main__":
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME":root,"HERMES_HOME":root+"/.hermes","NO_COLOR":"1","TERM":"dumb"},clear=True):
            with patch.object(socket.socket,"connect",blocked),patch("subprocess.Popen",blocked):
                print(json.dumps(asyncio.run(capture()),indent=2))
