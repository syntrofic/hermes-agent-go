"""Record the picker, insights and pinned pricing from the release oracle.

Run in the Go checkout with HERMES_SRC set and the oracle venv's Python.
"""
import argparse
from contextlib import chdir, redirect_stdout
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
from unittest.mock import patch

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
fixture = Path(__file__).resolve().parent / "sessions_fixture.db"
golden = fixture.parents[1] / "golden" / "sessions_views.json"
prices = fixture.parents[2] / "internal" / "store" / "insight_prices.json"
now = 1782864000  # 2026-07-01 UTC


def record():
    from agent.insights import InsightsEngine
    from agent import usage_pricing as pricing
    from hermes_cli.sessions_cmd import _cmd_browse
    from persistence_assembly import open_persistence_reader

    cells = ("input_cost_per_million", "output_cost_per_million",
             "cache_read_cost_per_million", "cache_write_cost_per_million")
    rates = {}
    for (provider, name), entry in sorted(pricing._OFFICIAL_DOCS_PRICING.items()):
        fields = cells + ("tier_threshold_tokens",) + tuple(k + "_above" for k in cells)
        vals = [getattr(entry, k) for k in fields]
        while vals and vals[-1] is None:
            vals.pop()
        rates[provider + "/" + name] = [None if v is None else float(v) for v in vals]
    prices.write_text("{\n" + ",\n".join("  " + json.dumps(k) + ": " + json.dumps(v) for k, v in rates.items()) + "\n}\n")

    cases = {"now": now, "browse": [], "insights": []}
    for source, limit, show_all in [(None, 500, False), (None, 500, True), ("cli", 0, False), ("telegram", 1, False), ("unknown", 2, False)]:
        with open_persistence_reader(Path("state.db").resolve()) as db:
            args = argparse.Namespace(source=source, limit=limit, all=show_all)
            out = io.StringIO()
            with redirect_stdout(out), patch("sys.stdin", io.StringIO("oops\n0\nq\n")), patch("curses.wrapper", side_effect=RuntimeError):
                _cmd_browse(args, persistence=db)
            cases["browse"].append({"source": source, "limit": limit, "all": show_all, "stdout": out.getvalue()})
    with sqlite3.connect("state.db") as db:
        db.executescript((fixture.parent / "session_insights_seed.sql").read_text())
    db.close()
    with (open_persistence_reader(Path("state.db").resolve()) as db,
          patch("time.time", return_value=now),
          patch.object(pricing, "_models_dev_pricing_entry", return_value=None),
          patch.object(pricing, "fetch_endpoint_model_metadata", return_value={}),
          patch.object(pricing, "fetch_model_metadata", return_value={})):
        engine = InsightsEngine(None, persistence=db)
        for days, source in [(7, None), (7, "cli"), (7, "discord"), (1, "cli"), (1000, "telegram"), (0, None)]:
            report = engine.generate(days=days, source=source)
            cases["insights"].append({"days": days, "source": source, "terminal": engine.format_terminal(report),
                                      "gateway": engine.format_gateway(report)})
    golden.write_text(json.dumps(cases, indent=2, ensure_ascii=False) + "\n")


with tempfile.TemporaryDirectory() as tmp, chdir(tmp):
    os.environ.update(HOME=tmp, HERMES_HOME=tmp, NO_COLOR="1", TZ="UTC", TERM="dumb")
    time.tzset()
    shutil.copyfile(fixture, "state.db")
    record()
