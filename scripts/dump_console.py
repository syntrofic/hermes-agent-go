#!/usr/bin/env python3
"""Extract the console allowlist and deterministic transcripts from v0.23.6."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
src = Path(os.environ.get("HERMES_SRC", ROOT / "src-hermes")).resolve()
if subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() != "a6d60eda2aa6d0bf59189a79647ca8e35600a141":
    raise SystemExit("Expected Hermes v0.23.6")
with tempfile.TemporaryDirectory() as d:
    os.chdir(d)
    os.environ.update(HOME=d, HERMES_HOME=str(Path(d) / ".hermes"), HERMES_LANG="en")
    sys.path.insert(0, str(src))
    from dataclasses import asdict
    from hermes_cli.console_engine import HermesConsoleEngine, _BLOCKED_TOP, _BLOCKED_PAIRS, _table_summary
    engine = HermesConsoleEngine()
    commands = {
        " ".join(c.path): dict(usage=c.usage, summary=c.summary, short=_table_summary(c.summary),
            mutating=c.mutating, confirmation=c.confirmation)
        for c in engine.commands.values()
    }
    contract = dict(commands=commands, blocked=sorted(_BLOCKED_TOP),
                    pairs={" ".join(k): v for k, v in _BLOCKED_PAIRS.items()})
    cases = ["", "history", "help", "hermes help config set", "history", "help sessions list",
             "hermes config edit", "chat hello", "status | cat", "x && y", "help badc",
             "config set foo bar", "cron pause abc", "send --to nowhere filler",
             "plugins install dummy", "sessions delete id","--version","config show '",
             "logs -f", "logs -n 1000", "sessions list --limit 201", "clear", "history", "exit"]
    transcript = [[line, asdict(engine.execute(line))] for line in cases]
    base = ROOT / "internal/console"
    for path, value in [(base / "commands.json", contract), (base / "testdata/repl.json", transcript)]:
        data = json.dumps(value, ensure_ascii=False, indent=1,sort_keys=True) + "\n"
        if "--check" in sys.argv:
            if path.read_text() != data:
                raise SystemExit(f"Drift in {path}")
        else:
            path.write_text(data)
    print(len(commands), "console commands,", len(transcript), "transcript steps")
