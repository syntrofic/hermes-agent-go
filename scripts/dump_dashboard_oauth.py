"""Capture OAuth cards and request errors with empty stores, no native helpers or HTTP."""
import asyncio
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("fixtures run offline")


async def capture(root):
    from fastapi import HTTPException
    from hermes_cli.web_models import OAuthSubmitBody
    from hermes_cli.web_routers import oauth as api
    with patch.object(api,"_require_token",lambda request:None):
        cards=await api.list_oauth_providers()
        out=[]
        for method,suffix,fn in [
            ("POST","/unknown/start",api.start_oauth_login("unknown",None)),
            ("POST","/qwen-oauth/start",api.start_oauth_login("qwen-oauth",None)),
            ("POST","/anthropic/start",api.start_oauth_login("anthropic",None)),
            ("DELETE","/nous",api.disconnect_oauth_provider("nous",None)),
            ("DELETE","/qwen-oauth",api.disconnect_oauth_provider("qwen-oauth",None)),
            ("POST","/unknown/submit",api.submit_oauth_code("unknown",OAuthSubmitBody(session_id="missing",code="TESTONLY"),None)),
            ("GET","/nous/poll/missing",api.poll_oauth_session("nous","missing")),
            ("DELETE","/sessions/missing",api.cancel_oauth_session("missing",None)),
            ("DELETE","/unknown",api.disconnect_oauth_provider("unknown",None)),
            ("GET","/nous/handoff",api.nous_handoff_status(None)),
        ]:
            code=200
            try:
                result=await fn
            except HTTPException as exc:
                code=exc.status_code
                result={"detail":exc.detail}
            out.append(dict(method=method,suffix=suffix,status=code,result=result))
    for row in cards["providers"]:
        assert not row["status"]["logged_in"]
        # The Go dashboard does not offer host commands that remove another CLI's files.
        if row.get("disconnect_command"):
            row["disconnect_command"] = None
            row["disconnect_hint"] = "Managed by that provider's CLI; remove it there."
    if "--catalog" in sys.argv:
        return cards["providers"]
    return {"providers":[row["id"] for row in cards["providers"]],"cases":out}


if __name__=="__main__":
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME":root,"HERMES_HOME":root+"/.hermes","NO_COLOR":"1","TERM":"dumb"},clear=True):
            Path(root,".hermes").mkdir()
            with patch.object(socket.socket,"connect",blocked),patch("subprocess.Popen",blocked):
                print(json.dumps(asyncio.run(capture(root)),indent=2).replace(root,"$HOME"))
