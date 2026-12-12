#!/usr/bin/env python3
"""Reproduce built-in metadata used by Ink from the pinned command registry."""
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
    from tui_gateway.command_discovery import command_catalog, slash_completions
    catalog = command_catalog(load_cfg=dict)
    if catalog["warning"] or catalog["plugin_commands"] or catalog["skills"]:
        raise SystemExit("Expected a clean upstream catalog")
    from hermes_cli.commands_completion import SlashCommandCompleter
    from prompt_toolkit.document import Document
    from prompt_toolkit.formatted_text import to_plain_text
    # The bare slash view sorts and limits commands. Search uses the entire
    # unranked registry so even aliases outside that view remain discoverable.
    data = {"catalog": catalog, "browse": slash_completions("/")["items"],
            "completions": [dict(text=c.text, display=to_plain_text(c.display),
                                 meta=to_plain_text(c.display_meta), kind="command")
                            for c in SlashCommandCompleter().get_completions(Document("/"), None)]}
    data["completions"].extend(i for i in data["browse"] if i["text"].startswith("/"))
    (ROOT / "internal/tuigateway/contracts/commands.json").write_text(
        json.dumps(data, ensure_ascii=False, indent=1) + "\n")
