"""Replay the pinned Webapp registry routes against a temporary empty machine."""
import asyncio
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("network and subprocesses must stay off")


def capture(root):
    from fastapi import HTTPException
    from hermes_cli import gateway_connections as store
    from hermes_cli.web_routers import gateway_connections as api
    from hermes_cli.web_routers import gateway_connections_reach as reach

    assert store.store_path().resolve().is_relative_to(root.resolve())
    operations = [
        ("GET", "", {}),
        ("POST", "", {"kind":"remote","label":"No key","url":"missing.invalid"}),
        ("POST", "", {"kind":"local","label":"Office"}),
        ("POST", "", {"kind":"remote","label":"Lab","url":"https://lab.invalid:443/base/?keep=no","token":"TESTONLY-session-123456","headers":{"CF-One":"TESTONLY-header-one","CF-Two":"TESTONLY-header-two","Authorization":"TESTONLY-not-permitted"}}),
        ("POST", "", {"id":"lab","kind":"remote","label":"Lab A","headers":{"CF-One":None}}),
        ("POST", "", {"kind":"cloud","label":"Lab A","url":"https://dup.invalid"}),
        ("POST", "", {"kind":"cloud","label":"Cloud","url":"https://cloud.invalid","org":"fixture"}),
        ("POST", "", {"kind":"ssh","label":"Box","host":"ssh unit@box.invalid:2222","remoteProfile":"studio"}),
        ("POST", "/launch-mode", {"mode":"last-used"}),
        ("POST", "/last-used", {"id":"box"}),
        ("POST", "/lab/primary", {}),
        ("POST", "/lab/primary", {}),
        ("POST", "/missing/primary", {}),
        ("POST", "/launch-mode", {"mode":"unsupported"}),
        ("POST", "/last-used", {"id":"missing"}),
        ("DELETE", "/local", {}),
        ("POST","/local/test",{}),
        ("POST","/cloud/test",{}),
        ("GET","/lab/oauth",{}),
        ("GET","/cloud/oauth",{}),
        ("DELETE","/cloud/oauth",{}),
        ("GET","/box/ssh",{}),
        ("GET","/local/ssh",{}),
        ("DELETE","/box/ssh",{}),
        ("DELETE", "/missing", {}),
        ("DELETE", "/lab", {}),
        ("DELETE", "/box", {}),
        ("GET", "", {}),
    ]
    out=[]
    for method, suffix, body in operations:
        cid=suffix.split('/')[1] if suffix else ""
        code=200
        try:
            if not suffix:
                result=api.save_connection(body) if method=="POST" else api.list_connections()
            elif suffix.endswith("/primary"):
                result=api.set_primary(cid)
            elif suffix=="/launch-mode":
                result=api.set_launch_mode(body)
            elif suffix=="/last-used":
                result=api.set_last_used(body)
            elif suffix.endswith("/test"):
                result=asyncio.run(api.test_connection(cid))
            elif suffix.endswith("/oauth"):
                result=asyncio.run(reach.oauth_status(cid) if method=="GET" else reach.oauth_sign_out(cid))
            elif suffix.endswith("/ssh"):
                result=asyncio.run(reach.ssh_status(cid) if method=="GET" else reach.ssh_disconnect(cid))
            else:
                result=api.remove_connection(cid)
        except HTTPException as exc:
            result={"detail":exc.detail}
            code=exc.status_code
        assert "TESTONLY" not in json.dumps(result)
        out.append(dict(method=method,suffix=suffix,body=body,code=code,response=result,revision=store.read_registry()["revision"]))
    return out


if __name__=="__main__":
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        Path(root,".hermes").mkdir()
        with patch.dict(os.environ, {"HOME":root,"HERMES_HOME":root+"/.hermes","NO_COLOR":"1","TERM":"dumb"},clear=True):
            with patch.object(socket.socket,"connect",blocked),patch("subprocess.Popen",blocked):
                print(json.dumps(capture(Path(root)),indent=2))
