"""Record provider CRUD against synthetic local configuration, with networking disabled."""
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("endpoint fixtures must stay offline")


def capture(root):
    from fastapi import HTTPException
    from hermes_cli.web_routers import config_env as api
    from hermes_cli.web_models import CustomEndpointUpdate
    from hermes_cli.config import read_raw_config, load_env
    home = Path(root, ".hermes")
    seed="""model:
  default: initial
  provider: custom
  base_url: https://old.invalid/v1
  api_key: TESTONLY-old-key
providers:
  Mixed.Id:
    name: Editor
    base_url: https://fixture.invalid/v1
    model: local
    key_env: TESTONLY_EDITOR
    context_length: 3072
custom_providers:
  - name: Old box
    base_url: https://oldbox.invalid/v1
    model: legacy
    api_key: TESTONLY-box-key
"""
    (home / "config.yaml").write_text(seed)
    cases = []
    endpoint = dict(name="Test panel",model="unit",base_url="https://provider.invalid/v1/",
                    api_mode="chat_completions",models=["one","two","unit"],context_length=8192,
                    discover_models=False)
    moved=dict(endpoint,base_url="https://another.invalid/v1")
    for method, suffix, body in [
        ("GET", "", None),
        ("POST", "/missing/activate",None),
        ("POST", "", dict(endpoint, name="")),
        ("POST", "", dict(endpoint, base_url="host")),
        ("POST", "", dict(endpoint, model=" ")),
        ("POST", "", dict(endpoint, api_key="***")),
        ("POST", "", dict(endpoint, api_key="TESTONLY-panel-key")),
        ("POST", "/test-panel/activate",None),
        ("GET", "", None),
        ("POST", "", moved),
        ("POST", "", dict(moved, api_key="TESTONLY-new-key",make_default=True)),
        ("GET", "", None),
        ("POST", "/Mixed.Id/activate",None),
        ("GET", "", None),
        ("DELETE","/Mixed.Id",None),
        ("DELETE","/test-panel",None),
        ("DELETE","/test-panel",None),
        ("POST", "/old-box/activate",None),
        ("GET", "", None),
        ("DELETE","/old-box",None),
    ]:
        case=dict(method=method,suffix=suffix,body=body,status=200)
        try:
            if method=="GET":
                result=api.list_custom_endpoints()
            elif method=="DELETE":
                result=api.delete_custom_endpoint(suffix[1:])
            elif suffix:
                result=api.activate_custom_endpoint(suffix.split("/")[1])
            else:
                result=api.upsert_custom_endpoint(CustomEndpointUpdate(**body))
        except HTTPException as exc:
            case["status"]=exc.status_code
            result={"detail":exc.detail}
        case["response"]=result
        case["model"]=read_raw_config().get("model")
        case["env"]=sorted(load_env().keys())
        cases.append(case)
    return dict(seed=seed,cases=cases)


if __name__=="__main__":
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME":root,"HERMES_HOME":root+"/.hermes","NO_COLOR":"1","TERM":"dumb"},clear=True):
            Path(root,".hermes").mkdir()
            with patch.object(socket.socket,"connect",blocked),patch("subprocess.Popen",blocked):
                print(json.dumps(capture(root),indent=2))
