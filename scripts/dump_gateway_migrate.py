"""Record read-only migration planner output using isolated fake process and unit inventories."""
from __future__ import annotations

import ast
from dataclasses import dataclass, field
from pathlib import Path
from types import SimpleNamespace
import json
import sys
from typing import Optional


def main():
    source = Path(sys.argv[1]) / "hermes_cli/gateway_migrate.py"
    tree = ast.parse(source.read_text(encoding="utf-8"))
    names = {"_service_label", "_remove_verb", "_signalled_gateways", "format_plan", "_plan_tail", "ProfileGateway"}
    tree.body = [node for node in tree.body
                 if isinstance(node, (ast.FunctionDef, ast.ClassDef)) and node.name in names]
    assert {node.name for node in tree.body} == names
    assert not any(isinstance(node, (ast.Import, ast.ImportFrom)) for node in ast.walk(tree))
    env = {"__name__": __name__, "Path": Path, "Optional": Optional, "dataclass": dataclass,
           "field": field, "MANIFEST_NAME": "gateway_migration.json"}
    exec(compile(tree, str(source), "exec"), env)
    root = Path("<ROOT>")
    default = env["ProfileGateway"]("default", root, None)
    child = env["ProfileGateway"]("work", root / "profiles/work", None)
    cases = []
    for dry, multi, flag in [(False, False, False), (True, False, False), (True, True, False), (True, True, True)]:
        rows = [default, child] if multi else [default]
        notice = ("Profiles created after the migration are served by the running multiplexer as soon as "
                  "they exist (it rescans profiles/ on create/delete and every 30s)." if multi else
                  "Only one profile exists: nothing to multiplex.")
        plan = SimpleNamespace(default_home=root, profiles=rows, default=default, standalone_by_config=[],
                               already_multiplexed=flag, interrupted=False, standalone_secondaries=[],
                               multiplex_flag_on=flag, live_served=[], manifest=None,
                               expected_served_names=[p.name for p in rows], target_service_kind=lambda: None,
                               blockers=[], notices=[notice])
        text = "\n".join(env["format_plan"](plan, dry_run=dry)) + "\n"
        cases.append(dict(dry=dry, multi=multi, flag=flag, stdout=text))
    dest = Path(__file__).resolve().parents[1] / "internal/gateway/testdata/migrate_plan.json"
    dest.write_text(json.dumps(cases, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
