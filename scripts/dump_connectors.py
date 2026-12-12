"""Record hermes_cli.connectors_cmd against an offline Portal and operation watcher.

Usage: python scripts/dump_connectors.py /path/to/hermes-agent > internal/cli/testdata/connectors.json
"""
import argparse
import contextlib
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

PORTAL = [
    dict(connectionId="mail/work", connector="gmail", alias="work", label="alpha@example.invalid", status="active"),
    dict(connectionId="mail-personal", connector="gmail", alias=None, label="beta@example.invalid", status="revoked"),
    dict(connectionId="mail-old", connector="gmail", alias=None, label="old@example.invalid", status="inactive", disabled=True),
    dict(connectionId="repo", connector="github", alias="office", label="dev", status="active"),
]
CATALOG = [dict(connector="googlecalendar", connected=False), dict(connector="gmail", connected=True)]
CASES = [
    "", "ls", "list", "accounts", "accounts GMAIL --all", "accounts slack",
    "connect github --reconnect", "connect github --reconnect --force", "connect gmail --reconnect",
    "connect gmail --reconnect --alias beta@example.invalid", "connect gmail --reconnect --alias old@example.invalid",
    "connect gmail --alias work", "connect googlecalendar", "connect gmail --alias 'Bad Name'",
    "disconnect gmail", "disconnect github", "disconnect github --yes",
    "disconnect gmail --alias old@example.invalid -y", "disconnect gmail --alias nowhere --yes",
    "rename gmail work --to home", "rename gmail beta@example.invalid --to personal",
    "rename gmail wrong --to spare", "rename gmail work --to 'Bad Name'",
]


class Portal:
    def list_accounts(self):
        return PORTAL

    def rename_account(self, connection_id, alias):
        calls.append(["rename", connection_id, alias])
        return {}

    def delete_account(self, connection_id):
        calls.append(["delete", connection_id])
        return {}


def start(names, *, action, profile_home, alias=None, repair_id=None):
    calls.append([action, names[0], repair_id or alias or ""])
    target = dict(state="connected")
    return SimpleNamespace(failed=False, operation=SimpleNamespace(snapshot=lambda: dict(targets=[target])))


def block_network(*args, **kwargs):
    raise AssertionError("external network access in connector fixture")


sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ, {"HOME": tmp, "HERMES_HOME": tmp + "/.hermes"}, clear=True), patch.object(socket.socket, "connect", block_network):
    from hermes_cli.subcommands.connectors import build_connectors_parser
    from hermes_cli.connectors_cmd import cmd_connectors
    from tools import connectors
    from tools.connectors import account, managed
    from tools.connectors.portal import client

    parser = argparse.ArgumentParser()
    build_connectors_parser(parser.add_subparsers(dest="command"))
    client.PortalConnectorClient = Portal
    account.find_or_start_operation = start
    account.wait_for_prepare = lambda _: None
    managed.managed_client = lambda **kw: SimpleNamespace(list_connectors=lambda: CATALOG)
    sys.stdin = io.StringIO()
    cases = []
    for enabled in (True, False):
        connectors.connectors_available = lambda: enabled
        for command in CASES if enabled else ["", "accounts", "connect gmail", "disconnect github --yes", "rename gmail work --to new"]:
            calls = []
            argv = ["connectors"] + shlex.split(command)
            stdout, stderr = io.StringIO(), io.StringIO()
            with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr):
                status = cmd_connectors(parser.parse_args(argv))
            cases.append(dict(argv=argv, enabled=enabled, status=status, calls=calls,
                              stdout=stdout.getvalue(), stderr=stderr.getvalue()))
    print(json.dumps(dict(accounts=PORTAL, catalog=CATALOG, cases=cases), indent=2, ensure_ascii=False))
