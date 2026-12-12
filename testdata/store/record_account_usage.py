"""Account-usage fixtures against the pinned Hermes Python implementation. Offline."""
import json
import os
import subprocess
import sys
import tempfile
import time
from contextlib import chdir
from datetime import UTC, datetime
from pathlib import Path
from unittest.mock import patch

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
golden = Path(__file__).resolve().parents[1] / "golden" / "account_usage.json"

class Fixture:
    def __init__(self, *a, **kw):
        pass

    def __enter__(self):
        return self

    def __exit__(self, *args):
        pass

    def get(self, path, headers):
        self.key = path.rsplit("/", 1)[1]
        return self

    def raise_for_status(self):
        pass

    def json(self):
        return {"data": payload[self.key]}

with tempfile.TemporaryDirectory() as temp, chdir(temp):
    os.environ.update(HOME=temp, HERMES_HOME=temp, CODEX_HOME=temp, NO_COLOR="1", TZ="UTC")
    time.tzset()
    from agent import account_usage as usage
    from hermes_cli.subcommands.usage import usage_snapshot_document

    docs = []
    usage._utc_now = lambda: datetime(2026, 1, 1, tzinfo=UTC)
    usage.resolve_runtime_provider = lambda **kw: {"api_key": "dummy", "base_url": "https://mock.invalid"}
    usage._get_json = lambda *a, **kw: payload
    for name, payload in [
        ("openai-codex", {"plan_type":"chatgpt_pro","rate_limit":{"primary_window":{"used_percent":52.5,"limit_window_seconds":604800,"reset_at":1767321000},"secondary_window":{"used_percent":0,"limit_window_seconds":18000,"reset_at":1767225840}},"rate_limit_reset_credits":{"available_count":1},"credits":{"has_credits":True,"balance":30.73}}),
        ("openai-codex", {"rate_limit":{"primary_window":{"used_percent":123.5}},"credits":{"has_credits":True,"unlimited":True},"rate_limit_reset_credits":{"available_count":2}}),
        ("anthropic", {"five_hour":{"utilization":0.322,"resets_at":"2026-01-01T02:00:00+00:00"},"seven_day":{"utilization":0.99,"resets_at":"2025-12-29T12:04:00-08:00"},"seven_day_opus":{"utilization":10.1},"seven_day_sonnet":{"utilization":0.0},"extra_usage":{"is_enabled":True,"used_credits":12.34,"monthly_limit":25}}),
        ("openrouter", {"credits":{"total_credits":50,"total_usage":25.5},"key":{"limit":10,"limit_remaining":3,"limit_reset":"monthly","usage":17.1,"usage_daily":1.0,"usage_weekly":6,"usage_monthly":10.9}}),
        ("openrouter", {"credits":{"total_credits":5,"total_usage":7},"key":{"limit":12,"limit_remaining":-1}}),
    ]:
        with patch.object(usage.httpx, "Client", Fixture):
            snap = usage._USAGE_FETCHERS[name](None,"sk-ant-oat-TESTONLY")
        docs.append(dict(provider=name, payload=payload, text="\n".join(usage.render_account_usage_lines(snap)), document=json.dumps(usage_snapshot_document(snap), indent=2)))
    golden.write_text(json.dumps(docs, indent=2, ensure_ascii=False)+"\n")
