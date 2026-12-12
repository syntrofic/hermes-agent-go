"""Record v0.23.6 transcript exports with the oracle Python, from the Go repo root.

    HERMES_SRC=/path/to/src-hermes /path/to/oracle/bin/python testdata/store/record_session_exports.py

The fixture stores HTML digests instead of duplicating the stylesheet for each case.
"""
import argparse
import contextlib
import datetime
import hashlib
import io
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time
import uuid
from unittest.mock import patch

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
fixture = Path(__file__).resolve().parent / "sessions_fixture.db"
output = fixture.parents[1] / "golden" / "sessions_transcripts.json"

sample = {
    "id": "two/一?#&\" <>",
    "started_at": 1700000000,
    "title": "A long title > 50 characters with a <b> and & 'quotes' {script_nonce} 🚀",
    "system_prompt": "<system> & 'quoted'",
    "model": "test/model",
    "source": "cli",
    "message_count": 6,
    "messages": [
        {"role": "system", "content": "persona"},
        {"role": "user", "id": 2, "timestamp": 1700000001, "platform_message_id": "evt-2", "content": [
            {"type": "text", "text": "Hello 世界"}, {"type": "image_url", "image_url": {"url": "data:,ignore"}},
            {"type": "other", "src": "🍎"}]},
        {"role": "assistant", "content": "Listing", "timestamp": 1700000002, "reasoning": "Think & test", "tool_calls": [
            {"id": "call_1", "function": {"name": "tool<'arg'>", "arguments": '{"env":["DB_PASSWORD=TESTONLY-passphrase"],"safe":"keep"}'}},
            {"function": {"name": "bad-json", "arguments": "{oops<&>"}}]},
        {"role": "tool", "tool_call_id": "call_1", "content": "a.txt\n<b>.txt", "timestamp": 1700000003},
        {"role": "assistant", "content": None, "reasoning_content": "other"},
        {"role": "session_meta", "content": "transcript metadata"},
        {"role": "foo\" <script> &", "content": "<b>tool</b>", "timestamp": "<a>"},
    ],
}


def freeze(stack):
    class FrozenDate(datetime.datetime):
        @classmethod
        def now(cls, tz=None):
            return cls(2026, 1, 2, 3, 4, 5, 678000, tzinfo=tz)
    ids = (uuid.UUID(int=i) for i in range(1, 100))
    stack.enter_context(patch("datetime.datetime", FrozenDate))
    stack.enter_context(patch("secrets.token_urlsafe", return_value="TESTONLY-NONCE"))
    stack.enter_context(patch("uuid.uuid4", side_effect=ids))
    stack.enter_context(patch("agent.trace_upload._now_iso", return_value="2026-01-02T03:04:05.678Z"))


def digest(s):
    return hashlib.sha256(s.encode()).hexdigest()


def make_goldens():
    from agent.trace_upload import build_trace_jsonl
    from hermes_cli.session_export_html import generate_multi_session_html_export
    from hermes_cli.session_export_md import render_session_markdown
    from hermes_cli.session_export import render_sessions_export
    from hermes_cli.sessions_cmd import _cmd_export
    from persistence_assembly import open_persistence_reader

    with contextlib.ExitStack() as stack:
        freeze(stack)
        stack.enter_context(patch("os.getcwd", return_value="/TESTONLY"))
        stack.enter_context(patch("time.time", return_value=1767323045.678))
        cases = {
            "sample": sample,
            "sample_html": digest(generate_multi_session_html_export([sample, {"id": "empty"}])),
            "sample_trace": build_trace_jsonl(sample["messages"], session_id=sample["id"], model=sample["model"]),
            "sample_prompts": render_sessions_export([sample], only="user-prompts"),
            "sample_md": render_sessions_export([sample], only="user-prompts", fmt="md"),
            "sample_qmd": render_session_markdown(sample, fmt="qmd"),
        }
    with open_persistence_reader(Path("state.db").resolve()) as db:
        cli = []
        for fmt, sid, dest, options in (
            ("html", "sess-alp", "html-dir/", {}),
            ("html", None, "history.html", {}),
            ("html", None, "empty.html", {"source": "missing"}),
            ("html", None, "unused.html", {"source": "cli", "dry_run": True}),
            ("html", None, "-", {}),
            ("html", None, None, {}),
            ("html", "missing", "missing.html", {}),
            ("html", None, "unused.html", {"only": "user-prompts"}),
            ("trace", "sess-alp", "trace-dir/", {}),
            ("trace", "sess-alpha", "-", {}),
            ("trace", None, "traces/", {"source": "cli"}),
            ("trace", "sess-empty", "-", {}),
            ("trace", "missing", "-", {}),
            ("trace", None, "-", {}),
            ("trace", None, "-", {"upload": True, "source": "cli"}),
            ("jsonl", "sess-alpha", "-", {"only": "user-prompts"}),
            ("md", None, "-", {"only": "user-prompts", "source": "cli"}),
            ("jsonl", "sess-alp", "json-out/", {}),
            ("jsonl", None, "cli-sessions.jsonl", {"source": "cli"}),
            ("jsonl", None, "unused.jsonl", {"source": "cli", "dry_run": True}),
            ("jsonl", None, "empty-jsonl/", {"source": "missing"}),
            ("jsonl", "sess-beta", "scrubbed.jsonl", {"redact": True}),
            ("jsonl", "sess-beta", "raw.jsonl", {}),
            ("jsonl", None, "all-dir/", {}),
            ("jsonl", None, "-", {"dry_run": True}),
            ("md", "sess-alpha", "single-md", {}),
            ("md", "sess-beta", "scrub-md", {"redact": True}),
            ("qmd", "sess-beta", "quarto", {}),
            ("qmd", "sess-empty", "empty-quarto", {}),
            ("md", None, "bulk-md/", {"source": "cli"}),
            ("qmd", None, "dry-qmd", {"source": "cli", "dry_run": True}),
            ("md", "lineage-a", "lineage", {"lineage": "logical"}),
            ("md", "lineage-b", "tip", {"lineage": "logical"}),
            ("md", "lineage-fork", "fork", {"lineage": "logical"}),
            ("qmd", "lineage-reset", "reset", {"lineage": "logical"}),
            ("md", None, None, {}),
            ("md", "sess-alpha", "none", {"delete_after_verified": True}),
            ("qmd", None, "none", {"delete_after_verified": True, "yes": True}),
            ("md", "missing", "-", {}),
        ):
            kwargs = dict(output=dest, session_id=sid, format=fmt, redact=False, no_redact=False, dry_run=False,
                          only=None, upload=False, public=False, delete_after_verified=False, yes=False, force=False)
            kwargs.update(options)
            args = argparse.Namespace(**kwargs)
            argv = ["sessions", "export", "--format", fmt]
            if sid:
                argv += ["--session-id", sid]
            for k, v in options.items():
                argv.append("--"+k.replace("_", "-"))
                if v is not True:
                    argv.append(v)
            if dest:
                argv.append(dest)
            out = io.StringIO()
            with contextlib.ExitStack() as stack, contextlib.redirect_stdout(out):
                freeze(stack)
                if fmt in ("md", "qmd"):
                    stack.enter_context(patch("time.time", return_value=1767323045.678))
                code = _cmd_export(args, persistence=db)
            case = {"argv": argv, "code": code or 0, "stdout": out.getvalue().replace(str(Path.cwd()), "/TESTONLY")}
            files = {}
            if dest and dest != "-":
                target = Path(dest)
                for path in ([target] if target.is_file() else sorted(target.glob("*"))):
                    files[str(path)] = digest(path.read_text().replace(str(Path.cwd()), "/TESTONLY"))
            case["files"] = files
            cli.append(case)
        cases["cli"] = cli
    return cases


with tempfile.TemporaryDirectory() as tmp, contextlib.chdir(tmp):
    os.environ.update(HOME=tmp, HERMES_HOME=tmp, NO_COLOR="1", TZ="UTC", TERM="dumb")
    time.tzset()
    shutil.copyfile(fixture, "state.db")
    with sqlite3.connect("state.db") as db:
        db.executescript((fixture.parent / "sessions_export_seed.sql").read_text())
    db.close()
    output.write_text(json.dumps(make_goldens(), indent=2, ensure_ascii=False) + "\n")
