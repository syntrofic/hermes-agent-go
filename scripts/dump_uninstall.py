"""Record read-only uninstall plans for a synthetic checkout. No removal is permitted."""
import contextlib
import io
import json
import os
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
from unittest.mock import patch


def blocked(*args, **kwargs):
    raise AssertionError("uninstall fixture is read-only")


sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
with tempfile.TemporaryDirectory() as tmp:
    base = Path(tmp).resolve()
    root = base / ".hermes"
    env = {"HOME": str(base), "HERMES_HOME": str(root), "NO_COLOR": "1", "TERM": "dumb"}
    with patch.dict(os.environ, env, clear=True):
        from hermes_cli import uninstall as cli, gui_uninstall as gui, steward, data_cleanup
        from hermes_cli.steward import steward_uninstall_message

        project = root / "hermes-agent"
        cli.get_project_root = lambda: project
        cli._perform_uninstall = blocked
        gui.uninstall_gui = blocked
        gui.packaged_gui_app_paths = lambda: []
        data_cleanup.remove_data = blocked
        cli._discover_named_profiles = lambda: [SimpleNamespace(name="test", path=root / "profiles" / "test")]
        scenarios = []
        files = {
            "config.yaml": "_config_version: 1\n",
            "auth.json": '{"providers": {}}',
            ".env": "TESTONLY=fake\n",
            "sessions/demo.json": "{}",
            "tools/runtime.txt": "keep",
            "profiles/test/config.yaml": "model: fixture",
            "cache/test.txt": "keep",
            "cron/.tick.lock": "",
            "cron/jobs.json": "[]",
            "hermes-agent/hermes_cli/__init__.py": "",
            "hermes-agent/.git/config": "",
            "hermes-agent/apps/desktop/dist/index.html": "test",
            "hermes-agent/node_modules/.fake": "",
        }
        for name, content in files.items():
            p = root / name
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text(content)
        for platform in ["darwin", "linux"]:
            with patch.object(sys, "platform", platform):
                for flags in [[], ["--full"], ["--data"], ["--gui"], ["--gui-summary"]]:
                    args = SimpleNamespace(dry_run=True, yes=False, full="--full" in flags)
                    with contextlib.redirect_stdout(io.StringIO()) as out:
                        if "--gui-summary" in flags:
                            print(json.dumps(gui.gui_install_summary(root)))
                        elif "--gui" in flags:
                            cli.run_gui_uninstall(args)
                        elif "--data" in flags:
                            cli.run_data_uninstall(args)
                        else:
                            cli.run_uninstall(args)
                    scenarios.append(dict(platform=platform, argv=["uninstall", "--dry-run", *flags],
                                          stdout=out.getvalue().replace(str(base), "<HOME>")))
        print(json.dumps(dict(files=files, cases=scenarios), indent=2, ensure_ascii=False))
        if len(sys.argv) > 2:
            refusals = {platform: {name: steward_uninstall_message(name, platform) for name in
                        ("docker", "desktop-app", "nix", "apt-termux", "{steward}")} for platform in ("darwin", "linux")}
            Path(sys.argv[2]).write_text(json.dumps(refusals, indent=2, ensure_ascii=False) + "\n")
