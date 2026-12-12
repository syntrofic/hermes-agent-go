"""Produce the fixture using only temporary paths and synthetic data."""
import json
import os
from pathlib import Path
import sys
import tempfile

with tempfile.TemporaryDirectory() as d:
    os.environ.update(HOME=d, HERMES_HOME=d)
    sys.path.insert(0, os.environ["HERMES_SRC"])
    from agent.vault_store import VaultStore

    store = VaultStore(Path(d) / "vault")
    public = store.add_item("login", "Example", {
        "identifier_type": "email", "identifier": "test@example.invalid",
        "password": "fixture-only", "otp_secret": "JBSWY3DPEHPK3PXP",
    }, "https://Example.invalid:443/a")
    root = Path(__file__).parent
    fixture = {"key": store._key_path.read_text().strip(), "encrypted": store._vault_path.read_text(),
               "metadata": public.to_dict()}
    (root / "fixture.json").write_text(json.dumps(fixture, indent=2) + "\n")
