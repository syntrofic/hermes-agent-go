"""Record static provider names and key-variable names for the auth CLI.

Run using the upstream oracle environment and supply the upstream source path.
The output intentionally contains only registration metadata.
"""
import json
import os
from pathlib import Path
import sys
from tempfile import TemporaryDirectory


def main():
    root = Path(__file__).resolve().parents[1]
    sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
    with TemporaryDirectory() as tmp:
        os.environ.clear()
        os.environ.update(HOME=tmp, HERMES_HOME=str(Path(tmp) / ".hermes"))
        from hermes_cli import auth
        from hermes_cli.auth_plugin_providers import canonical_registry_rows
        from providers import unlisted_provider_names

        providers = {
            name: {"kind": spec.auth_type, "env": list(spec.api_key_env_vars or ()), "name": spec.name, "url": spec.inference_base_url or ""}
            for name, spec in auth.PROVIDER_REGISTRY.items()
        }
        providers["openrouter"] = {"kind": "api_key", "env": ["OPENROUTER_API_KEY"], "name": "OpenRouter", "url": "https://openrouter.ai/api/v1"}
        canonical = {name for name, _ in canonical_registry_rows()} | {"openrouter"}
        data = {"providers": providers, "aliases": auth._plugin_aliases(), "known": sorted(canonical), "listed": sorted(canonical - unlisted_provider_names())}
        dest = root / "internal/cli/auth_pool_catalog.json"
        dest.write_text(json.dumps(data, indent=1, sort_keys=True) + "\n")


if __name__ == "__main__":
    main()
