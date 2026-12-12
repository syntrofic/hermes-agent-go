"""Record CLI policy for a synthetic package inventory with an in-memory advisory fixture."""
import argparse
import contextlib
import importlib.metadata
import io
import json
import os
from pathlib import Path
import shlex
import socket
import sys
import tempfile
from types import SimpleNamespace
from unittest.mock import patch

FILES = {
    "plugins/demo/requirements.txt": "fixture-lib[extra]==1.2.0 ; python_version >= '3'\nnot-pinned>=3\n-r ignored.txt\n",
    "plugins/demo/requirements-dev.txt": "fixture-check==2.4\n",
    "plugins/.ignored/requirements.txt": "invisible==1\n",
    "plugins/extra/pyproject.toml": '[project]\ndependencies = ["fixture-report==1.2.3", "floating"]\n[project.optional-dependencies]\ntest = ["fixture-debug==2"]\n',
    "config.yaml": "mcp_servers:\n  npm-demo:\n    command: npx\n    args: ['-y', '@fixture/mcp@0.9.0']\n  python-demo:\n    command: /local/bin/uvx\n    args: ['--with', 'fixture-bridge==0.6.0']\n  floating:\n    command: npx\n    args: ['no-pin']\n",
}
VENV = [("fixture-core", "0.4.0"), ("Fixture-Core", "0.4.0"), ("hermes-agent", "0.0.0")]
IDS = {"fixture-check": ["TEST-02"], "fixture-lib": ["TEST-01", "TEST-03"], "fixture-core": ["TEST-01"],
       "@fixture/mcp": ["TEST-04"], "fixture-bridge": ["TEST-05"]}
RECORDS = {
    "TEST-01": {"summary": "  Fixture package maintenance update.  ", "database_specific": {"severity": "Moderate"},
                "affected": [{"ranges": [{"events": [{"fixed": "2"}, {"fixed": "2"}, {"fixed": "3"}]}]}]},
    "TEST-02": {"summary": "Fixture update", "affected": [{"ecosystem_specific": {"severity": "LOW"}}]},
    "TEST-03": {"summary": "Fixture test " * 12, "database_specific": {"severity": "High"}},
    "TEST-04": {"summary": "Sample — 世界", "database_specific": {"severity": "critical"}},
    "TEST-05": {"summary": "No assigned severity"},
}


def blocked(*args, **kwargs):
    raise AssertionError("network disabled")


def fake_request(url, payload=None):
    if payload is not None:
        queries.extend(payload["queries"])
        return {"results": [{"vulns": [{"id": key} for key in IDS.get(item["package"]["name"], [])]}
                            for item in payload["queries"]]}
    return RECORDS[url.rsplit("/", 1)[-1]]


sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ, {"HOME": tmp, "HERMES_HOME": tmp + "/.hermes"}, clear=True), patch.object(socket.socket, "connect", blocked):
    for rel, data in FILES.items():
        path = Path(tmp) / ".hermes" / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(data)
    from hermes_cli.subcommands.security import build_security_parser
    from hermes_cli import security_audit as audit
    from hermes_cli import mcp_config
    from ruamel.yaml import YAML

    parser = argparse.ArgumentParser()
    build_security_parser(parser.add_subparsers(dest="command"), cmd_security=audit.cmd_security_audit)
    importlib.metadata.distributions = lambda: [SimpleNamespace(metadata={"Name": name}, version=v) for name, v in VENV]
    mcp_config._get_mcp_servers = lambda: YAML(typ="safe").load(FILES["config.yaml"])["mcp_servers"]
    audit._http_json = fake_request
    cases = []
    for command in ["", "audit", "audit --json", "audit --skip-venv --skip-mcp", "audit --skip-mcp --fail-on high",
                    "audit --skip-plugins --skip-mcp --fail-on moderate", "audit --skip-plugins --json --fail-on low",
                    "audit --skip-venv --skip-plugins --skip-mcp", "audit --skip-venv --skip-plugins --skip-mcp --json"]:
        argv = ["security"] + shlex.split(command)
        queries = []
        with contextlib.redirect_stdout(io.StringIO()) as out, contextlib.redirect_stderr(io.StringIO()) as err:
            code = audit.cmd_security_audit(parser.parse_args(argv))
        cases.append(dict(argv=argv, stdout=out.getvalue(), stderr=err.getvalue(), code=code, queries=queries))
    print(json.dumps(dict(files=FILES, venv=VENV, ids=IDS, records=RECORDS, cases=cases), ensure_ascii=False, indent=2))
