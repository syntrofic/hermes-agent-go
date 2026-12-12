"""Use the v0.23.6 interpreter and an isolated file to record the log follower."""
import contextlib
import io
import os
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch

with tempfile.TemporaryDirectory() as tmp:
    os.environ.update(HOME=tmp, HERMES_HOME=str(Path(tmp) / ".hermes"))
    sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
    from hermes_cli import logs

    path = logs.log_file_path("agent")
    path.parent.mkdir(exist_ok=True, parents=True)
    old = "2026-12-01 07:11:04 ERROR tools.file: before id=123\n"
    path.write_text(old + old)
    pending = [
        " continuation before new record\n"
        "2026-12-01 07:11:04 INFO tools.file: skip id=123\n hidden\n"
        "2026-12-01 07:11:04 ERROR cli: skip id=123\n"
        "2026-12-01 07:11:04 ERROR tools.file: skip id=456\n"
        "2026-12-01 07:11:05 WARNING tools.file: new id=123\n traceback\n"
    ]

    def append_or_interrupt(delay):
        assert delay == 0.3
        if not pending:
            raise KeyboardInterrupt
        with path.open("a") as stream:
            stream.write(pending.pop())

    output = io.StringIO()
    with patch.object(logs.time, "sleep", append_or_interrupt), contextlib.redirect_stdout(output):
        logs.tail_log(num_lines=1, follow=True, level="warning", session="123", component="tools")
    Path(sys.argv[2]).write_text(output.getvalue())
