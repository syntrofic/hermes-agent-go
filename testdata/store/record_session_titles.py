"""Record retitle-skills with upstream extraction and a synthetic title transport."""
import argparse
import io
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import tempfile
from contextlib import chdir, redirect_stdout
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
base = Path(__file__).resolve().parent
golden = base.parent / "golden" / "session_titles.json"

with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
    os.environ.update(HOME=tmp, HERMES_HOME=tmp, NO_COLOR="1", TZ="UTC", TERM="dumb")
    from hermes_cli.sessions_cmd import cmd_sessions
    from hermes_cli.subcommands.sessions import build_sessions_parser
    parser = argparse.ArgumentParser()
    build_sessions_parser(parser.add_subparsers(), cmd_sessions=cmd_sessions)
    shutil.copyfile(base / "sessions_fixture.db", "state.db")
    cases = []
    rows = [
        ["work", "Original", '[IMPORTANT: The user has invoked the "work" skill. The full skill content is loaded below.]\nContents hidden\nThe user has provided the following instruction alongside the skill invocation: Fix  checkout!\n\n[Runtime note: secret]', "Fix checkout"],
        ["team", "Original bundle", '[IMPORTANT: The user has invoked the "team" skill bundle,\nUser instruction: improve code\n\n[Loaded as part of the team bundle]', "Fix checkout"],
        ["auto", "Original auto", '[IMPORTANT: The "quick" skill is auto-loaded. Follow its instructions for this session.]\nsecret then run them with the terminal tool using the absolute path.\n[Skill setup note: done]\n\nTest  report', "$ df -h /"],
        ["bare", "Original bare", '[IMPORTANT: The user has invoked the "quick" skill. The full skill content is loaded below.]', "Code changes"],
    ]
    prompts = {}
    def mock_llm(*, messages, **kwargs):
        assert kwargs["task"] == "title_generation"
        snippet = messages[1]["content"]
        prompts[snippet] = messages[0]["content"]
        inputs.append(snippet)
        title = {"/work — Fix checkout!": "Fix checkout", "/team — improve code": "Fix checkout", "Test report": "$ df -h /", "/quick": "Code changes"}[snippet]
        message = SimpleNamespace(content=json.dumps({"title":title}))
        return SimpleNamespace(choices=[SimpleNamespace(message=message)])
    with patch("agent.title_generator.call_llm", side_effect=mock_llm):
        for i, flags in enumerate(["", "--limit 2", "--limit 0", "--apply"]):
            if i == 1:
                with sqlite3.connect("state.db") as db:
                    for n, (sid, title, text, _) in enumerate(rows):
                        db.execute("INSERT INTO sessions(id, source, title, started_at,message_count) VALUES (?, 'cli', ?, ?, 1)", (sid,title,1710000000+n))
                        db.execute("INSERT INTO messages(session_id, role, content, timestamp) VALUES (?, 'user', ?, 1710000005)", (sid,text))
            args = ["retitle-skills", *flags.split()]
            out = io.StringIO()
            inputs = []
            with redirect_stdout(out):
                code = cmd_sessions(parser.parse_args(["sessions", *args]))
            with sqlite3.connect("state.db") as db:
                titles = dict(db.execute("SELECT id,title FROM sessions WHERE id IN ('work','auto','team','bare')"))
            cases.append(dict(args=args, code=code or 0, stdout=out.getvalue(), inputs=inputs, titles=titles))
    assert len(prompts) == 4
    golden.write_text(json.dumps(dict(rows=rows, cases=cases, prompt=next(iter(prompts.values()))), ensure_ascii=False, indent=2) + "\n")
