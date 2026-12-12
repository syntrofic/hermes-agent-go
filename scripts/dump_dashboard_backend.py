"""Record read-only backend status variants from fake manifests, no services."""
import asyncio
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from types import SimpleNamespace
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("fixtures run offline")


async def capture(root):
    from hermes_cli.web_routers import backend_migration as m
    home=Path(root,".hermes")
    path=home/"backend_migration.json"
    (home/"logs").mkdir()
    (home/"logs/backend-migration.log").write_text("test log\nhttps://user:TESTONLY@fixture.invalid\n")
    refusal=home/"backend_migration/detached-refused.json"
    refusal.parent.mkdir()
    manifest=dict(state="done",step="attach",steps=[dict(name="start",state="done")],
                  gateway={},dial={},backups={},old_backend={},started_at=10.0,
                  old_address="http://127.0.0.1:5000",new_address="http://127.0.0.1:6000")
    request=SimpleNamespace(app=SimpleNamespace(state=SimpleNamespace(ui_surface="dashboard")))
    host=SimpleNamespace(home=home,same_process=lambda *args:False)
    out=[]
    for name,entry in [
        ("none",None),("done",dict(manifest,finished_at=100.0)),
        ("running",dict(manifest,state="running",pid=0)),
        ("rolled_back",dict(manifest,state="rolled_back",message="bad address; rolled back")),
        ("failed",dict(manifest,state="failed",message="failed check; rollback incomplete")),
        ("incomplete",dict(state="running")),("invalid",dict(state="what")),
        ("refusal",dict(manifest,finished_at=100.0)),
    ]:
        if entry is not None:
            path.write_text(json.dumps(entry))
        if name=="refusal":
            refusal.write_text(json.dumps(dict(at=101.0,mode="restore",exit_code=2,reason="fixture")))
        with patch.object(m,"_host",lambda _:host):
            response=await m.backend_migration_status(request)
        result=json.loads(response.body)
        result.pop("now")
        out.append(dict(name=name,entry=entry,response=result))
    return json.loads(json.dumps(out).replace(str(home),"$HOME"))


if __name__=="__main__":
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME":root,"HERMES_HOME":root+"/.hermes","NO_COLOR":"1","TERM":"dumb"},clear=True):
            Path(root,".hermes").mkdir()
            with patch.object(socket.socket,"connect",blocked),patch("subprocess.Popen",blocked):
                print(json.dumps(asyncio.run(capture(root)),indent=2))
