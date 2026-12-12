"""Regenerate the bundled MCP manifests and offline responses from Hermes v0.23.6."""
import json
import os
from pathlib import Path

src = Path(os.environ["HERMES_SRC"])
repo = Path(__file__).resolve().parents[1]
catalog = {p.parent.name: p.read_text() for p in sorted((src / "optional-mcps").glob("*/manifest.yaml"))}
assert len(catalog) >= 60, "expected the pinned optional-mcps archive"
(repo / "internal/mcp/catalog_v0236.json").write_text(json.dumps(catalog, indent=2, ensure_ascii=False) + "\n")

import sys
import tempfile
from unittest.mock import patch

sys.path.insert(0, str(src))
with tempfile.TemporaryDirectory() as home, patch.dict(os.environ, {
    "HOME": home, "HERMES_HOME": home, "HERMES_DISABLE_LAZY_INSTALLS": "1",
    "HERMES_OPTIONAL_MCPS": str(src / "optional-mcps"), "NO_COLOR": "1",
}), patch("socket.socket.connect", side_effect=AssertionError("offline")):
    import tui_gateway.server as server
    from hermes_cli.web_routers.mcp import _catalog_entry_json, _mcp_server_summary
    from hermes_cli.mcp_config import _get_mcp_servers
    from hermes_cli.mcp_catalog import list_catalog
    rows = []
    def rpc(op, **params):
        method = op if op in ("reload.mcp", "mcp.catalog") else "mcp.servers." + op
        req = dict(method=method, id=len(rows) + 1, params=params)
        result = server._methods[method](req["id"], params)
        result.get("result", {}).pop("checked_at", None)
        rows.append({"request": req, "response": result})

    rpc("reload.mcp")
    rpc("mcp.catalog")
    rpc("list")
    rpc("status")
    rpc("add")
    rpc("add", name="unknown", preset="bad")
    rpc("add", name="unknown", config={})
    rpc("add", name="local", preset="codex")
    rpc("add", name="local", preset="codex")
    rpc("oauth.start", name="local")
    rpc("add", name="web", config={"url": "https://fixture.invalid/mcp", "disabled": True},
        bearer_token="Bearer TESTONLY-bearer")
    rpc("oauth.start", name="web")
    rpc("set_api_key", name="web", value="Bearer")
    rpc("set_api_key", name="web", value="Bearer TESTONLY-web", env_var="DEMO_MCP_KEY")
    rpc("set_api_key", name="local", value="TESTONLY-local")
    rpc("add", name="air", preset="airtable")
    rpc("oauth.start", name="air", client_redirect_uri="https://invalid.example/callback")
    rpc("list")
    rpc("status")
    http_rows = [_mcp_server_summary(k,v) for k,v in sorted(_get_mcp_servers().items())]
    for verb in ["poll", "callback", "cancel"]:
        rpc("oauth." + verb, name="air", session_id="expired")
    rpc("test", name="missing")
    for n in ["air", "local", "web", "missing"]:
        rpc("remove", name=n)
    rpc("list", profile="__unknown__")
    result = dict(rpc=rows, http_rows=http_rows, http_catalog=[_catalog_entry_json(e, False, False) for e in list_catalog()],
                  empty_revision=server._compute_mcp_rev())
    (repo / "testdata/golden/oracle/mcp_admin.json").write_text(json.dumps(result, indent=2, ensure_ascii=False)+"\n")
