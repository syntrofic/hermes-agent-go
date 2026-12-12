"""Record a Codex projection without touching the host or starting a Codex process."""
import json
import os
import subprocess
import sys
import tempfile
from contextlib import chdir
from pathlib import Path

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
root = Path(__file__).resolve().parents[2]
golden = root / "testdata/golden/codex_runtime.json"

with tempfile.TemporaryDirectory() as temp, chdir(temp):
    os.environ.update(HOME=temp, HERMES_HOME=temp, CODEX_HOME=temp, NO_COLOR="1")
    from hermes_cli import codex_runtime_plugin_migration as migration
    rows = []
    for entry in [
        {"command":"node", "args":["server.js", 1], "cwd":"/tmp", "env":{"SAMPLE":"hello", "O":True}, "timeout":"10.0", "enabled":False},
        {"url":"https://example.invalid", "headers":{"X-Name":"a\"b"}, "connect_timeout":2.5, "transport":"sse", "sampling":{}},
        {"command":"dummy", "url":"https://example.invalid", "timeout":"no", "unexpected":"metadata"},
        {"description":"neither"},
        {"command":"hello\nworld", "env":{"A.B":"a\nb\\c"}},
    ]:
        server, skipped = migration._translate_one_server("sample", entry)
        block = migration.render_codex_toml_section({"demo.server":server} if server else {}, plugins=[{"name":"test", "enabled":False}], default_permission_profile=":workspace")
        rows.append({"entry": entry, "skipped":skipped, "block":block})
    golden.write_text(json.dumps(rows, ensure_ascii=False, indent=2) + "\n")
