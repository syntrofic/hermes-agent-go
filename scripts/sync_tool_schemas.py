"""Refresh Go's v0.23.6 tool definitions from the independent recorded surfaces."""
import json
from pathlib import Path

root = Path(__file__).resolve().parents[1]
golden = root / "testdata/golden"
dest = root / "internal/tools/schemas"
snapshots = {}
for path in sorted((golden / "prompt_surface/tools").glob("*.json")):
    snapshots[path.stem] = json.loads(path.read_text())
    if not (dest / path.name).exists() or json.loads((dest / path.name).read_text()) != snapshots[path.stem]:
        (dest / path.name).write_bytes(path.read_bytes())

for name, row in json.loads((golden / "tools_registry.json").read_text()).items():
    schema = row["schema"]
    assert schema["name"] == name
    if name in snapshots:
        if schema == snapshots[name]:
            continue
        # Prompt-specific overrides can change available parameters as well as text.
        name += ".registry"
    (dest / (name + ".json")).write_text(json.dumps(schema, ensure_ascii=False, indent=2) + "\n")
