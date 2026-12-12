"""Refresh archive and host-merge expectations from the pinned offline checkout."""
import io
import json
import os
import subprocess
import sys
import tempfile
from contextlib import chdir, redirect_stdout
from pathlib import Path

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
root = Path(__file__).resolve().parents[2]
golden = root / "testdata/golden/backup.json"
with tempfile.TemporaryDirectory() as tmp, chdir(tmp), redirect_stdout(io.StringIO()):
    os.environ.update(HOME=tmp, HERMES_HOME=str(Path(tmp, ".hermes")), NO_COLOR="1", TZ="UTC", TERM="dumb")
    from hermes_cli import backup, backup_keep_host as host
    bots = [{"id": key, "label": label, "names": list(names)}
            for key, (label, names) in host._bot_platforms().items()]
    (root / "internal/backup/messaging_bots.json").write_text(json.dumps(bots, ensure_ascii=False, indent=2) + "\n")
    paths = [
        ".env", "gateway.pid", "gateway_state.json", "cron.pid", "processes.json",
        "gateway.lock", ".hermes_history", "auth.json", "state.db-wal", "state.db-shm",
        "state.db-journal", "state.db", "state.db.replaced-123", "logs/keep", "skills/.archive/keep",
        "browser-profile/key", "browser-profiles/key", "browser_profiles/key", "models/weights", "node/npm",
        "tools/uv", "installs/python", "runtimes/bin", "skills/one/models/x", "skills/cache/item",
        "lost+found/root", "portal-recovery/root", "cache/generated/x", "cache/images/y", "cache/catalog.json",
        "cache/screenshots/file", "cache/citations/data", "cache/audio/data", "cache/documents/data", "cache/videos/data",
        "provider-plugins/runtime/entry", "provider-plugins/user/entry", "platforms/whatsapp/bridge.log",
        "whatsapp/bridge.log.1", "whatsapp/bridge.log.2", "hermes-agent/x", "skills/abc/hermes-agent/x",
        "site-packages/x", "sub/venv/x", "sub/.pytest_cache/x", "sub/checkpoints/x", "skills/__pycache__/x",
        "backups/x", "state-snapshots/y", "sub/a.pyc", "sub/a.pyo", "op_cache.json", "bws_cache.enc.json",
        "bws_cache.json", "photon-sidecar.json", "install_id", "webapp/callback", "shared/nous_auth.json",
    ]
    cases = {"paths": [], "env": [], "bots": [], "quick": list(backup._QUICK_STATE_FILES)}
    for name in ["", "profiles/blue/"]:
        for p in paths:
            rel = name + p
            cases["paths"].append({"rel": rel, "exclude": backup._should_exclude(Path(rel)), "skip": backup._import_skipped(rel)})
    for archive, live in [
        ("MAIN=yes\nNOUS_A=source\n", "NOUS_A=live\nHERMES_B=live\n"),
        ("NOUS_A=one\nNOUS_A=two\n", "NOUS_A=one\nNOUS_A=two\n"),
        ("# tokens\nexport HERMES_TEST=drop\nREGULAR=yes\n", "API_SERVER_KEY=test\n"),
        ("", "TOOL_GATEWAY_A=a\nTOOL_GATEWAY_A=b\nOTHER=discard\n"),
        ("NOUS_MISSING=drop\n", ""),
    ]:
        cases["env"].append({"archive": archive, "live": live, "result": host.merge_env(archive, live)})
    for cfg, env in [
        ({}, "TELEGRAM_BOT_TOKEN=test\nWHATSAPP_ENABLED=false\n"),
        ({"discord": {"enabled": True, "key": "retained"}, "gateway": {"platforms": {"slack": {"enabled": "yes"}}}}, ""),
        ({"platforms": {"telegram": {"enabled": False}}}, "TELEGRAM_BOT_TOKEN=test\n"),
        ({"gateway": {"whatsapp": {"enabled": 1}}, "webhook": {"enabled": True}}, "DISCORD_BOT_TOKEN=ok\n"),
        ({"local": {"enabled": True}}, "WHATSAPP_ENABLED=yes\n"),
    ]:
        merged, disabled = host.messaging_off(cfg, env)
        cases["bots"].append({"cfg": cfg, "env": env, "merged": merged, "disabled": disabled})
    golden.write_text(json.dumps(cases, ensure_ascii=False, indent=2) + "\n")
