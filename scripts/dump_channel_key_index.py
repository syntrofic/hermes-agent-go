#!/usr/bin/env python3
"""Dump official v0.23.6 hermes_cli.profile_channels.ChannelKeyIndex tables in the ambient (no user
plugin) scope: platform ids, prefixes (longest first), declared channel env keys, policy keys, the
prefixes shared with tools, and the enable-credential sets _shared_adapters_active checks.
Run with HOME/HERMES_HOME pointing at a throwaway home:
oracle/venv/bin/python scripts/dump_channel_key_index.py internal/cli/data/channel_key_index.json"""
import json, sys
from hermes_cli import profile_channels as pc

idx = pc.ChannelKeyIndex(None)
creds = {}
from gateway import config_env
for platform, names in config_env._ENV_ENABLE_CREDENTIALS.items():
    creds[platform.value] = sorted(names)
entries = pc._registry_entries()
for e in entries:
    if e.env_enable_credentials:
        creds.setdefault(e.name, sorted(e.env_enable_credentials))
for f in pc._left_core_platforms():
    creds.setdefault(f.platform, sorted(f.enable_env))
for e in entries:
    creds.setdefault(e.name, sorted(e.required_env))
out = {
    "platforms": idx.platforms,
    "prefixes": [[p, pid] for p, pid in idx._prefixes],
    "declared": dict(sorted(idx.declared.items())),
    "policy": sorted(idx.policy),
    "policy_markers": list(pc._POLICY_MARKERS),
    "shared": {k: list(v) for k, v in sorted(idx.shared.items())},
    "enable_credentials": {k: creds[k] for k in sorted(creds) if k in idx.shared},
    "gateway_policy_id": pc.GATEWAY_POLICY_ID,
    "gateway_owner_keys": list(pc._GATEWAY_OWNER_KEYS),
}
json.dump(out, open(sys.argv[1], "w"), indent=1)
print(len(out["platforms"]), "platforms;", len(out["declared"]), "declared;", out["shared"])
