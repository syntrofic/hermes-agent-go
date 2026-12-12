"""Record local tool search and describe cases from the official v0.23.6 code.

Usage: <oracle>/bin/python scripts/oracle_deferred.py ../src-hermes testdata/golden/oracle/deferred_local.json
"""
import json
import os
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
from unittest.mock import patch


def record():
    from tools import deferral, tool_search_catalog

    root = Path(__file__).resolve().parents[1]
    reg = json.loads((root / "testdata/golden/tools_registry.json").read_text())
    visible = json.loads((root / "internal/tools/oneshot_tools.json").read_text())
    deferred = [
        "browser_vault", "manage_connections", "cronjob_manage",
        "session_search", "process_manage", "todo_list", "text_to_speech",
    ]
    defs = visible + [{"type": "function", "function": reg[name]["schema"]} for name in deferred]

    def entry(name):
        if name in reg:
            return SimpleNamespace(toolset=reg[name]["toolset"], schema=reg[name]["schema"])

    cases = []

    def capture(name, args):
        dispatch = getattr(deferral, "dispatch_" + name)
        result = json.loads(dispatch(args, current_tool_defs=defs))
        cases.append({"name": name, "args": args, "result": result})

    with (
        patch.object(deferral, "connections_in_scope", return_value=False),
        patch.object(deferral, "hidden_declared_sources", return_value=[]),
        patch.object(deferral, "_registry_entry", side_effect=entry),
        patch.object(tool_search_catalog, "_registry_entry", side_effect=entry),
    ):
        assert set(deferral._tool_def_names(deferral._deferrable_in(defs))) == set(deferred)
        for args in [
            {"queries": ["process_manage", "background processes", "poll", "terminal"]},
            {"queries": ["speech", "todo", "session_search", "unknownword"]},
            {"queries": ["task", "list", "search", "compare", "running processes", "show recent tasks"], "limit": 2},
            {"queries": ["browser", "connect", "scheduling", "session_id", "action", "中文"]},
            {"queries": " process_manage "}, {"queries": []}, {}, {"queries": ["abc"] * 8},
        ]:
            capture("tool_search", args)
        for args in [
            {"names": ["process_manage", "terminal", "process_manage", "does_not_exist"]},
            {"names": "todo_list"}, {"names": []}, {}, {"names": list("abcdefghijk")},
        ]:
            capture("tool_describe", args)
    return cases


if __name__ == "__main__":
    sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
    out = Path(sys.argv[2]).resolve()
    with tempfile.TemporaryDirectory() as home:
        os.environ.clear()
        os.environ.update(HOME=home, HERMES_HOME=home + "/hermes", PATH="/usr/bin:/bin")
        os.chdir(home)
        data = record()
    out.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")
