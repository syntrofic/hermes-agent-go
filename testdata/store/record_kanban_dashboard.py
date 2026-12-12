"""Static v0.23.6 Kanban dashboard fields and default workflow, without starting a server."""
from contextlib import chdir
from dataclasses import fields
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from unittest.mock import patch

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
root = Path(__file__).resolve().parents[2]
with tempfile.TemporaryDirectory() as temp, chdir(temp), patch.dict(os.environ, {"HOME":temp, "HERMES_HOME":temp, "NO_COLOR":"1"}, clear=True):
    from hermes_cli import kanban_db as kb, kanban_workflow, kanban_diagnostics
    from plugins.kanban.dashboard import plugin_api as api
    catalog={name:[field.name for field in fields(getattr(kb,name))] for name in ("Task","Run","Event","Comment","Attachment")}
    catalog.update(Columns=list(api.BOARD_COLUMNS), Workflow=kanban_workflow.DEFAULT_WORKFLOW.to_dict(), Severity=list(kanban_diagnostics.SEVERITY_ORDER), Estimate=api._ESTIMATE_SYSTEM_PROMPT)
    (root/"internal/kanban/dashboard.json").write_text(json.dumps(catalog,ensure_ascii=False,indent=2)+"\n")
