#!/usr/bin/env python3
"""Dump the official v0.23.6 child-env scrub tables (terminal_backends.local_env_policy and
hermes_cli._subprocess_compat) to internal/proc/env_policy.json. Run on a throwaway home:
HOME=<tmp> HERMES_HOME=<tmp>/.hermes oracle/venv/bin/python scripts/dump_env_policy.py <out.json>"""
import json, sys
import terminal_backends.local as L
import terminal_backends.local_env_policy as P
import hermes_cli._subprocess_compat as C
from hermes_cli.config import PLATFORM_SECRET_ENV_SUFFIXES, core_declared_env_names, OPTIONAL_ENV_VARS
from agent.delegation_context import KANBAN_ENV_KEYS, DELEGATED_CHILD_ENV_MARKER
from gateway.bridged_env import BRIDGED_ENV_MARKER_PREFIX
out = {
    "provider_blocklist": sorted(P._HERMES_PROVIDER_ENV_BLOCKLIST),
    "always_strip": sorted(P._ALWAYS_STRIP_FOLDED),
    "plugin_terminal_strip": sorted(P._plugin_terminal_env_strip_keys()),
    "adapter_secret_env": sorted(P._ADAPTER_SECRET_ENV),
    "optional_env_vars": sorted(OPTIONAL_ENV_VARS),
    "core_declared_env_names": sorted(n.upper() for n in core_declared_env_names()),
    "platform_secret_suffixes": list(PLATFORM_SECRET_ENV_SUFFIXES),
    "force_prefix": P._HERMES_PROVIDER_ENV_FORCE_PREFIX,
    "bridged_marker_prefix": BRIDGED_ENV_MARKER_PREFIX,
    "terminal_first_party_prefixes": list(P._TERMINAL_FIRST_PARTY_ENV_PREFIXES),
    "active_venv_markers": list(P._ACTIVE_VENV_MARKER_VARS),
    "supervised_identity_vars": list(P._SUPERVISED_PROCESS_IDENTITY_VARS),
    "gateway_profile_pin_env": P.GATEWAY_PROFILE_PIN_ENV,
    "kanban_env_keys": sorted(KANBAN_ENV_KEYS),
    "delegated_child_env_marker": DELEGATED_CHILD_ENV_MARKER,
    "git_config_overrides": [[k, v] for k, v in C._GIT_CONFIG_OVERRIDES.items()],
    "git_config_inject_prefixes": list(C._GIT_CONFIG_INJECT_PREFIXES),
    "git_location_env": list(C._GIT_LOCATION_ENV),
    "no_driver_diff_flags": list(C.NO_DRIVER_DIFF_FLAGS),
    "diff_rendering_subcommands": sorted(C._DIFF_RENDERING_SUBCOMMANDS),
    "git_value_opts": sorted(C._GIT_VALUE_OPTS),
    "no_lazy_fetch_env": C.NO_LAZY_FETCH_ENV,
}
json.dump(out, open(sys.argv[1], "w"), indent=1, sort_keys=True)
open(sys.argv[1], "a").write("\n")
