"""Record the official column edits used to identify rows salvaged without a schema."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
spec = importlib.util.spec_from_file_location("history", src / "persistence/sqlite/admin/_schema_history.py")
history = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = history
sys.dont_write_bytecode = True
spec.loader.exec_module(history)
dest = Path(__file__).resolve().parents[2] / "internal/store/session_schema_history.json"
tables = {table: {"base": spec.base, "edits": [edits for _, edits in spec.events]}
          for table, spec in history.SCHEMA_HISTORY.items()}
dest.write_text(json.dumps(tables, ensure_ascii=False, separators=(",", ":")) + "\n")
