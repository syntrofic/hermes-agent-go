#!/usr/bin/env python3
"""Dump official v0.23.6 profile_channels tables used by `hermes profile list` credential-collision
warnings: credential_env_keys() and the platforms that declare credential_exclusive=False.
Run with HOME/HERMES_HOME pointing at a throwaway home:
oracle/venv/bin/python scripts/dump_profile_channels.py internal/cli/data/profile_channels.json"""
import json, sys
from hermes_cli.profile_channels import credential_env_keys, non_exclusive_platforms
keys = credential_env_keys()
out = {"credential_env_keys": dict(sorted(keys.items())),
       "non_exclusive": sorted(non_exclusive_platforms(None, set(keys.values())))}
json.dump(out, open(sys.argv[1], "w"), indent=1)
print(len(keys), "keys;", out["non_exclusive"])
