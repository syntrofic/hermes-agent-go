"""Capture offline v0.23.6 recovery on a disposable database and fake home."""
import argparse
from contextlib import chdir, redirect_stdout
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
base = Path(__file__).resolve().parent
golden = base.parent / "golden" / "sessions_recovery.json"

with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
    os.environ.update(HOME=tmp, HERMES_HOME=tmp, NO_COLOR="1", TZ="UTC", TERM="dumb")
    from hermes_cli.sessions_cmd import cmd_sessions
    from hermes_cli.subcommands.sessions import build_sessions_parser
    parser = argparse.ArgumentParser()
    build_sessions_parser(parser.add_subparsers(), cmd_sessions=cmd_sessions)
    shutil.copyfile(base / "sessions_fixture.db", "source.db")
    cases = []
    for flags in ["", "--inspect-only --output illegal.db", "--inspect-only --allow-partial",
                  "--output source.db", "--output source.db-wal", "--output invalid.db --chunk-size 0",
                  "--inspect-only --report inspection.json", "--inspect-only --report inspection.json",
                  "--output rebuilt.db --chunk-size 3", "--output salvaged.db --allow-partial"]:
        args = ["recover", "--source", "source.db", *flags.split()]
        out = io.StringIO()
        with redirect_stdout(out):
            code = cmd_sessions(parser.parse_args(["sessions", *args]))
        entry = dict(args=args, code=code or 0, stdout=out.getvalue())
        if "Recovery report:" in out.getvalue():
            report = Path(out.getvalue().split("Recovery report: ")[1].splitlines()[0])
            data = json.loads(report.read_text())
            for k in ("disk_space", "source_fingerprint", "inspection"):
                if k == "inspection" and k in data:
                    data[k].pop("source_fingerprint", None)
                else:
                    data.pop(k, None)
            entry["report"] = data
        cases.append(entry)
    golden.write_text(json.dumps(cases, indent=2, ensure_ascii=False).replace(str(Path.cwd()),"$ROOT") + "\n")
