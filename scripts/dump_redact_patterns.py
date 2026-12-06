#!/usr/bin/env python3
"""Dump agent/redact*.py module-level regexes and string tables (v0.23.6) for internal/redact.
Usage (cwd = src-hermes): oracle/venv/bin/python scripts/dump_redact_patterns.py > internal/redact/data/patterns.json"""
import importlib, json, re, sys, pkgutil
mods = ["agent.redact"] + sorted("agent."+m.name for m in pkgutil.iter_modules(["agent"]) if m.name.startswith("redact_")) + ["agent.redaction.field_dumps"]
out = {}
for mn in mods:
    m = importlib.import_module(mn)
    d = {}
    for k, v in vars(m).items():
        if isinstance(v, re.Pattern):
            d[k] = {"re": v.pattern, "flags": int(v.flags) & ~re.UNICODE}
        elif isinstance(v, (frozenset, set)) and all(isinstance(x, str) for x in v):
            d[k] = {"set": sorted(v)}
        elif isinstance(v, tuple) and v and all(isinstance(x, re.Pattern) for x in v):
            for i, x in enumerate(v):
                d[f"{k}[{i}]"] = {"re": x.pattern, "flags": int(x.flags) & ~re.UNICODE}
        elif isinstance(v, tuple) and all(isinstance(x, str) for x in v):
            d[k] = {"tuple": list(v)}
        elif isinstance(v, str) and k.isupper() or (isinstance(v,str) and k.startswith("_") and k[1:2].isupper()):
            d[k] = {"str": v}
    if mn == "agent.redact_spaced_cfg":  # built lazily (functools.cache) from agent.redact parts
        for k, x in zip(("_patterns.dotted", "_patterns.anchored"), m._patterns()):
            d[k] = {"re": x.pattern, "flags": int(x.flags) & ~re.UNICODE}
    out[mn] = d
json.dump(out, sys.stdout, indent=1, ensure_ascii=False)
