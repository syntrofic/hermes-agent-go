"""Record synthetic importer cases with the exact agent-importers catalog pin."""
import hashlib
import importlib
import json
import os
import sys
import tempfile
from contextlib import chdir
from pathlib import Path

plugin = Path(os.environ["HERMES_AGENT_IMPORTERS_SRC"]).resolve()
root = Path(__file__).resolve().parents[2]
output = root / "testdata/golden/agent_import.json"
# NousResearch/hermes-official-plugins f814c83d070944b376f16b20379867d64cef3d4b
expected = '4f70bbf34c59e872a1d7beaefa28c19bc838ffb821cef3ee7e806ea4d9f16fe7'
assert hashlib.sha256(b"".join(p.read_bytes() for p in sorted(plugin.glob("*.py")))).hexdigest() == expected
sys.path.insert(0, str(plugin.parent))
sys.dont_write_bytecode = True
with tempfile.TemporaryDirectory() as temp, chdir(temp):
    os.environ.update(HOME=temp, HERMES_HOME=temp, NO_COLOR="1", TZ="UTC", TERM="dumb")
    imp = importlib.import_module(plugin.name + ".importer")
    grok = importlib.import_module(plugin.name + ".grok_bot")
    ob = importlib.import_module(plugin.name + ".openbot")
    cases = {"markdown": [], "schedules": [], "rules": [], "grok": []}
    for text in [
        "Short paragraph\ncontinued\n\n- First\n- Second\n- SECOND\n",
        "# AGENTS.md\n## Behavior\n- Prefer tests.\n### Scripts\n* Check output.\n## More\n1. Read carefully",
        "# CLAUDE.md\n## Context\nbefore\n\x60\x60\x60\n- skipped\n\x60\x60\x60\nafter\n",
        "|column|type|\n|--|--|\n# Section\n- 世界\n* 世界\n",
        "First\n\n first  \n\n1. Another note\n2. one more",
        "# MEMORY.md\n# Other\n### Third\nA\nB",
    ]:
        cases["markdown"].append({"input": text, "output": imp.extract_markdown_entries(text)})
    for name in "AUTH ENV LANG authKey password HOME GH_TOKEN my_private_key ACCESS_KEY_ID provider_credential API-KEY abc_secret tokenUser".split():
        cases["rules"].append({"input": name, "secret": imp.is_secret_key(name)})
    for schedule in [
        dict(kind="hourly", minute=7),
        dict(kind="daily", time="07:15"),
        dict(kind="weekdays", time="10:30"),
        dict(kind="weekly", time="12:00", weekday=6),
        dict(kind="monthly", time="22:10", day=8),
        dict(kind="once", date="2026-07-01", time="09:00"),
        dict(kind="custom", expression="15/30 7 * * *"),
        dict(kind="custom", expression="*/15 7 * * *"),
        *(dict(kind="interval", unit=u, amount=a, anchorAt="2026-05-20T13:07:00Z")
          for u, a in [("minutes", 1), ("minutes", 15), ("hours", 4), ("days", 1), ("days", 3)]),
        dict(kind="advanced", months=[2,6], days=dict(kind="days-of-week", days=[2,5]), time=dict(kind="at-time", time="06:50")),
        dict(kind="advanced", months=list(range(1,13)), days=dict(kind="every-day"), time=dict(kind="interval", unit="hours", amount=3)),
        dict(kind="unknown"),
    ]:
        zone = "America/New_York"
        cases["schedules"].append({"schedule": schedule, "zone": zone, "output": ob.schedule_to_cron(schedule, zone) or ""})
    for text in [
        '{"name":"sample","instructions":"Demo"}',
        '[{"name":"a","instructions":"one"},{"name":"b","title":"two"}]',
        '{“bots”:[{“name”:“Echo”,“memories”:[“A”,]},]}',
        '{"bots":[{"name":"A","memories":["First","Repeated"]},{"name":"a","memories":["Repeated","Last"]}]}',
        '{"bots":[{"name":"A","instructions":"Sample sk-abcdefghijklmnopqrstuvwxyz"}]}',
        '\x60\x60\x60json\n{"bots":[{"name":"A","skills":[{"name":"One"}]}]}\n\x60\x60\x60\n\x60\x60\x60json\n{"bots":[{"name":"A","skills":[{"name":"Two"}]}]}\n\x60\x60\x60',
    ]:
        bots, n = grok.redact_secrets(grok.parse_export(text))
        cases["grok"].append({"input": text, "output": bots, "redacted": n})
    output.write_text(json.dumps(cases, ensure_ascii=False, indent=2) + "\n")
