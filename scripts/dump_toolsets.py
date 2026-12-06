#!/usr/bin/env python3
"""Dump official v0.23.6 toolset tables (static + registry view after `hermes tools list` imports)
to internal/toolsets/toolsets_data.json. Run with HOME/HERMES_HOME pointing at a throwaway home:
oracle/venv/bin/python scripts/dump_toolsets.py <out.json>"""
import json, sys
from hermes_cli.config import load_config
import tools.toolsets as T
from hermes_cli import tools_config as TC
from hermes_cli.toolset_scope import _TOOLSET_PLATFORM_RESTRICTIONS
cfg = load_config()
T._get_platform_tools(cfg, "cli", include_default_mcp_servers=False)
eff = TC._get_effective_configurable_toolsets()
plugin_keys, scoped = T._plugin_toolset_view()
from hermes_cli.tools_config_mcp import _known_tool_platforms
known_platforms = sorted(_known_tool_platforms())
names = sorted(set(T.get_all_toolsets()) | set(T.RETIRED_CORE_BUNDLES) | set(plugin_keys)
               | {T._platform_default_toolset(p) for p in known_platforms})
out = {
 "core_tools": list(T._HERMES_CORE_TOOLS),
 "toolsets": {k: {"tools": list(v.get("tools", [])), "includes": list(v.get("includes", [])),
                  "posture": bool(v.get("posture")), "platforms": sorted(v["platforms"]) if "platforms" in v else None}
              for k, v in T.TOOLSETS.items()},
 "toolset_order": list(T.TOOLSETS),
 "retired": {k: {"tools": list(v.get("tools", []))} for k, v in T.RETIRED_CORE_BUNDLES.items()},
 "platforms": {k: v for k, v in T.PLATFORMS.items()},
 "platform_order": list(T.PLATFORMS),
 "configurable": [list(x) for x in T.CONFIGURABLE_TOOLSETS],
 "default_off": sorted(T._DEFAULT_OFF_TOOLSETS),
 "recently_shipped": sorted(T._RECENTLY_SHIPPED_TOOLSETS),
 "restrictions": {k: sorted(v) for k, v in _TOOLSET_PLATFORM_RESTRICTIONS.items()},
 "legacy_map": T._LEGACY_TOOLSET_MAP,
 "config_only": sorted(TC._CONFIG_ONLY_TOOLSETS),
 "plugin_toolsets": [list(x) for x in eff if x[0] not in {k for k,_,_ in T.CONFIGURABLE_TOOLSETS}],
 "plugin_keys": sorted(plugin_keys),
 "plugin_default_platforms": {k: sorted(v) for k, v in scoped.items()},
 "known_platforms": known_platforms,
 "registry_aliases": T._get_registry_toolset_aliases(),
 "resolved": {n: T.resolve_toolset(n) for n in names},
 "resolved_static": {n: T.resolve_toolset(n, include_registry=False) for n in names},
 "valid": sorted(n for n in names if T.validate_toolset(n)),
 "bundle_non_core": {n: sorted(T.bundle_non_core_tools(n)) for n in names if n.startswith("hermes-") or (T.get_toolset(n) or {}).get("posture")},
}
json.dump(out, open(sys.argv[1], "w"), indent=1, ensure_ascii=False, sort_keys=True)
print(len(names), "toolsets")
