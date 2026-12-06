#!/usr/bin/env python3
"""Dump official v0.23.6 profile path tables used by export/import/create (credential stores,
export allow/deny lists, clone tables, PM runtime roots). Run with HOME/HERMES_HOME pointing at a
throwaway home: oracle/venv/bin/python scripts/dump_profile_tables.py internal/cli/data/profile_tables.json"""
import json, sys
from hermes_cli import profiles as p
from hermes_cli.home_data_layout import PM_RUNTIME_ROOT_DIRS
out = {
 "credential_paths": sorted(p.PROFILE_CREDENTIAL_PATHS),
 "store_copy_re": p._STORE_COPY_RE.pattern,
 "export_credential_files": sorted(p._EXPORT_CREDENTIAL_FILES),
 "default_export_include_root": sorted(p._DEFAULT_EXPORT_INCLUDE_ROOT),
 "default_export_exclude_root": sorted(p._DEFAULT_EXPORT_EXCLUDE_ROOT),
 "pm_runtime_root_dirs": sorted(PM_RUNTIME_ROOT_DIRS),
 "profile_dirs": list(p._PROFILE_DIRS),
 "clone_config_files": list(p._CLONE_CONFIG_FILES),
 "clone_subdir_files": list(p._CLONE_SUBDIR_FILES),
 "clone_all_strip": list(p._CLONE_ALL_STRIP),
 "clone_all_default_exclude_root": sorted(p._CLONE_ALL_DEFAULT_EXCLUDE_ROOT),
 "clone_all_history_exclude_root": sorted(p._CLONE_ALL_HISTORY_EXCLUDE_ROOT),
 "placeholder_env": p._PLACEHOLDER_ENV,
}
json.dump(out, open(sys.argv[1], "w"), indent=1)
print({k: len(v) for k, v in out.items()})
