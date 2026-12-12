"""Check encrypted vault interchange between the installed Go port and pinned Python."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile

binary = Path(sys.argv[1]).resolve()
sys.path.insert(0, os.environ["HERMES_SRC"])
with tempfile.TemporaryDirectory() as d:
    os.environ.update(HOME=d, HERMES_HOME=d, NO_COLOR="1", TERM="dumb", COLUMNS="200")
    from agent.vault_store import VaultStore

    store = VaultStore(Path(d) / "vault")
    original = store.add_item("login", "Example", {
        "identifier_type": "username", "identifier": "example", "password": "python-example",
    }, "https://example.invalid")
    def run(*args, text=""):
        p = subprocess.run([binary, "vault", *args], input=text, capture_output=True, check=True,
                           text=True, timeout=10)
        assert all(s not in p.stdout + p.stderr for s in ("go-example", "python-example"))
        return p.stdout

    assert original.id in run("list")
    run("add", "--kind", "login", text="Second\nhttps://example.invalid\nusername\nsecond\ngo-example\n\n")
    first, second = store.list_items()
    assert store.resolve_secret(first.id)["password"] == "python-example"
    assert store.resolve_secret(second.id)["password"] == "go-example"
    run("rm", first.id)
    assert store.list_items() == [second]
    assert store.remove_item(second.id)
    assert "Vault is empty" in run("list")
    print("Fernet roundtrip passed")
