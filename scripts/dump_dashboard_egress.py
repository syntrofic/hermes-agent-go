"""Record plain-text egress summaries with no real executable or network."""
import json
import os
import sys
import tempfile
from types import SimpleNamespace
from unittest.mock import patch
import socket


def blocked(*args, **kwargs):
    raise AssertionError("fixtures run offline")


def capture():
    from hermes_cli import proxy_cli as m
    status = SimpleNamespace(binary_path=None, binary_version=None, config_path=None,
        ca_cert_path=None,tunnel_port=9090,pid=0,listening=False,configured=False)
    token = SimpleNamespace(real_env_name="TESTONLY_VAR",proxy_token="TESTONLY-mapped-secret",
                            upstream_hosts=["unit.invalid"])
    rows=[]
    for enabled in (False,True):
        with patch.object(m.ip,"get_status",return_value=status), \
             patch.object(m.ip,"load_mappings",return_value=[token] if enabled else []), \
             patch.object(m.ip,"discover_uncovered_providers",return_value=[]), \
             patch.object(m,"load_config",return_value={"proxy":{"enabled":enabled}}):
            rows.append({"text":m.format_status_text()})
    return rows


if __name__=="__main__":
    sys.path.insert(0,sys.argv[1])
    with tempfile.TemporaryDirectory() as root:
        with patch.dict(os.environ, {"HOME":root,"HERMES_HOME":root+"/.hermes","NO_COLOR":"1","TERM":"dumb"},clear=True):
            with patch.object(socket.socket,"connect",blocked),patch("subprocess.Popen",blocked):
                print(json.dumps(capture(),indent=2))
