"""Replay v0.23.6 against a private copy of sessions_fixture.db, never the user's history."""
import argparse
from contextlib import chdir, closing, redirect_stdout
import io
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
from unittest.mock import patch

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
base = Path(__file__).resolve().parent
golden = base.parent / "golden" / "sessions_maintenance.json"


def record():
    from hermes_cli.sessions_cmd import cmd_sessions
    from hermes_cli.subcommands.sessions import build_sessions_parser
    parser = argparse.ArgumentParser()
    build_sessions_parser(parser.add_subparsers(), cmd_sessions=cmd_sessions)
    cases = []
    shutil.copyfile(base / "sessions_fixture.db", "state.db")
    with closing(sqlite3.connect("state.db")) as db:
        db.executescript((base / "session_maintenance_seed.sql").read_text())
    for command, stdin in [
        ("clean-markers --dry-run", ""),
        ("clean-markers", ""),
        ("clean-markers --no-backup", ""),
        ("repair-prompts", ""),
        ("repair-prompts --json", ""),
        ("repair-prompts --apply", ""),
        ("repair-prompts --apply", "n\n"),
        ("repair-prompts --apply --json", ""),
        ("repair-prompts", ""),
        ("repair-prompts sess-be --json", ""),
        ("repair-prompts sess-be --apply", "yes\n"),
        ("repair-prompts sess-be", ""),
        ("repair-prompts nomatch --json", ""),
        ("refresh-prompts --json", ""),
        ("refresh-prompts --session sess-ga --json", ""),
        ("refresh-prompts --session sess-be", ""),
        ("refresh-prompts --session nomatch", ""),
        ("refresh-prompts", ""),
        ("repair-routing --max-gap-seconds 2.5", ""),
        ("repair-routing", ""),
        ("repair-routing --apply", ""),
        ("repair-routing --apply", "no\n"),
        ("repair-routing --apply", "y\n"),
        ("repair-routing", ""),
        ("optimize-storage --no-vacuum -y", ""),
        ("repair --check-only", ""),
        ("set-journal-mode wal", ""),
        ("set-journal-mode delete --db none.db", ""),
        ("set-journal-mode delete", ""),
        ("set-journal-mode delete", ""),
    ]:
        args = command.split()
        out = io.StringIO()
        with redirect_stdout(out), patch("sys.stdin", io.StringIO(stdin)):
            code = cmd_sessions(parser.parse_args(["sessions", *args]))
        stdout = out.getvalue().replace(str(Path.cwd()), "$HOME")
        stdout = re.sub("pre-clean-markers-backup-[0-9_]+", "pre-clean-markers-backup-STAMP", stdout)
        cases.append(dict(args=args, stdin=stdin, stdout=stdout, code=code or 0))
    golden.write_text(json.dumps(cases, indent=2, ensure_ascii=False) + "\n")


def profile_repair():
    from hermes_cli.sessions_cmd import cmd_sessions
    from hermes_cli.subcommands.sessions import build_sessions_parser
    parser = argparse.ArgumentParser()
    build_sessions_parser(parser.add_subparsers(), cmd_sessions=cmd_sessions)
    seed = Path("profiles/work")
    seed.mkdir(parents=True)
    for target, sql in [(Path("."), "profile_repair_seed.sql"), (seed, "profile_repair_work.sql")]:
        shutil.copyfile(base / "sessions_fixture.db", target / "state.db")
        with closing(sqlite3.connect(target / "state.db")) as db:
            db.executescript((base / sql).read_text())
    Path("config.yaml").write_text("gateway:\n  multiplex_profiles: true\n")
    Path("gateway_voice_mode.json").write_text('{"telegram:65":"all"}')
    Path("sessions").mkdir(exist_ok=True)
    Path("sessions/sessions.json").write_text('{"agent:gone:local:dm:bad":{},"_saved":1}')
    cases = []
    for flags in ["", "--json", "--legacy-main rekey --json", "--legacy-main move --json",
                  "--legacy-main rekey --apply", "--legacy-main rekey --apply --json", "--json"]:
        args = ["repair-profiles", *flags.split()]
        out = io.StringIO()
        with redirect_stdout(out), patch("sys.stdin", io.StringIO("n\n")):
            code = cmd_sessions(parser.parse_args(["sessions", *args]))
        stdout = re.sub("[0-9]{8}-[0-9]{6}-repair-profiles", "STAMP-repair-profiles", out.getvalue())
        cases.append(dict(args=args, stdin="n\n", stdout=stdout, code=code or 0))
    (golden.parent / "sessions_profiles.json").write_text(json.dumps(cases, indent=2, ensure_ascii=False) + "\n")



with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
    os.environ.update(HOME=tmp, HERMES_HOME=tmp, NO_COLOR="1", TZ="UTC", TERM="dumb")
    record()


with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
    os.environ.update(HOME=tmp, HERMES_HOME=tmp, NO_COLOR="1", TZ="UTC", TERM="dumb")
    os.environ.pop("GATEWAY_MULTIPLEX_PROFILES", None)
    profile_repair()
