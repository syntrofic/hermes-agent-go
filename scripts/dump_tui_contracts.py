#!/usr/bin/env python3
"""Dump official v0.23.6 tui_gateway params contracts as a compact shape table (lane 08).

Output: {"methods": {name: shape}, "defs": {Model: {"extra": "forbid"|"allow"|"ignore", "fields": [[name, shape]]}}}
where shape is null (scalar / open), {"ref": Model}, {"list": shape}, {"dict": shape} or {"union": [shape]}.
Field order is definition order (pydantic validates fields in that order). Plus a probe corpus:
validate_params on generated extra-key inputs, so Go replays the exact 4000 text.
Usage: oracle/venv/bin/python scripts/dump_tui_contracts.py <src-hermes> <out-shapes.json> <out-probes.json>
"""
import json, sys
SRC, OUT, PROBES = sys.argv[1:4]
sys.path.insert(0, SRC)
from tui_gateway import server  # noqa: F401  (imports every contracts.* module)
from tui_gateway.contracts import registry

defs = {}

def shape(s, root):
    if s is None:
        return None
    if "$ref" in s:
        return {"ref": s["$ref"].split("/")[-1]}
    if "allOf" in s and len(s["allOf"]) == 1:
        return shape(s["allOf"][0], root)
    if "anyOf" in s:
        parts = [shape(x, root) for x in s["anyOf"] if x.get("type") != "null"]
        parts = [p for p in parts]
        if len(parts) == 1:
            return parts[0]
        if all(p is None for p in parts):
            return None
        return {"union": parts}
    t = s.get("type")
    if t == "array":
        inner = shape(s.get("items"), root) if s.get("items") else None
        return {"list": inner} if inner else None
    if t == "object" and "properties" not in s:
        ap = s.get("additionalProperties")
        inner = shape(ap, root) if isinstance(ap, dict) else None
        return {"dict": inner} if inner else None
    return None

def model_entry(name, s, root):
    ap = s.get("additionalProperties", None)
    extra = "forbid" if ap is False else ("allow" if ap is True or isinstance(ap, dict) else "ignore")
    return {"extra": extra, "fields": [[k, shape(v, root)] for k, v in s.get("properties", {}).items()]}

methods = {}
for name, c in sorted(registry.METHODS.items()):
    js = c.params.model_json_schema(mode="validation")
    for dn, ds in js.get("$defs", {}).items():
        defs[dn] = model_entry(dn, ds, js)
    top = c.params.__name__
    defs.setdefault(top, model_entry(top, js, js))
    methods[name] = {"ref": top}
json.dump({"methods": methods, "defs": dict(sorted(defs.items()))}, open(OUT, "w"), indent=1, sort_keys=False)

# Probe corpus: top-level extra keys (two, to pin the first-reported order) and, for each nested
# model field, one extra key inside it.
probes = []
for name, c in sorted(registry.METHODS.items()):
    cases = [{"zz_extra": 1}, {"b_extra": 1, "a_extra": 2}]
    entry = defs[c.params.__name__]
    for fname, fs in entry["fields"]:
        if fs and "ref" in fs and defs.get(fs["ref"], {}).get("extra") == "forbid":
            cases.append({fname: {"zz_nested": 1}})
        if fs and "list" in fs and fs["list"] and "ref" in fs["list"] and defs.get(fs["list"]["ref"], {}).get("extra") == "forbid":
            cases.append({fname: [{"zz_nested": 1}]})
        if fs and "list" in fs and fs["list"] and "union" in fs["list"]:
            cases.append({fname: [{"zz_nested": 1}]})
    for p in cases:
        _, problem = registry.validate_params(c, p)
        probes.append({"method": name, "params": p, "problem": problem})
json.dump(probes, open(PROBES, "w"), indent=1, ensure_ascii=False)
print(len(methods), "methods,", len(defs), "models,", len(probes), "probes")
