#!/usr/bin/env python3
"""Dump official v0.23.6 profile tables: credential_env_keys(), platforms with credential_exclusive=False
(`profile list` warnings), and the reserved / subcommand / memory-provider names (`profile alias`).
Run with HOME/HERMES_HOME pointing at a throwaway home:
oracle/venv/bin/python scripts/dump_profile_channels.py internal/cli/data/profile_channels.json"""
import json, sys
from hermes_cli.profile_channels import credential_env_keys, non_exclusive_platforms
from hermes_cli.profiles import _RESERVED_NAMES, _HERMES_SUBCOMMANDS
from plugins.memory import list_memory_provider_names
keys = credential_env_keys()
out = {"credential_env_keys": dict(sorted(keys.items())),
       "non_exclusive": sorted(non_exclusive_platforms(None, set(keys.values()))),
       "reserved_names": sorted(_RESERVED_NAMES), "hermes_subcommands": sorted(_HERMES_SUBCOMMANDS),
       "memory_provider_names": sorted(list_memory_provider_names())}
json.dump(out, open(sys.argv[1], "w"), indent=1)
print(len(keys), "keys;", out["non_exclusive"])
