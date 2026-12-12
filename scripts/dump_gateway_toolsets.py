"""Emit TUI registry labels from Hermes v0.23.6 in an empty profile.

Usage: <oracle>/bin/python scripts/dump_gateway_toolsets.py ../src-hermes
"""
import json
import os
from pathlib import Path
import sys
import tempfile


def capture():
    import tools.toolsets as t
    static = {key: row["description"] for key, row in t.TOOLSETS.items()}
    import tools.schemas as schemas
    all_tool_names = set()
    for key in t.TOOLSETS:
        all_tool_names.update(t.resolve_toolset(key))
    owners = {name: schemas.get_toolset_for_tool(name) for name in sorted(all_tool_names)}
    return {"descriptions": static, "toolsets": owners}


if __name__ == "__main__":
    sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
    out = Path(__file__).resolve().parent.parent / "internal/tuigateway/toolset_metadata.json"
    with tempfile.TemporaryDirectory() as tmp:
        os.environ.clear()
        os.environ.update(HOME=tmp, HERMES_HOME=str(Path(tmp) / ".hermes"), PATH="/usr/bin:/bin")
        os.chdir(tmp)
        data = capture()
    out.write_text(json.dumps(data, ensure_ascii=False, sort_keys=True, indent=2) + "\n")
