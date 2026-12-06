#!/usr/bin/env python3
"""Copy the official bundled plugin manifests (plugin.yaml / plugin.yml / plugin.json) into
internal/plugins/data/bundled, keeping their relative paths. Discovery reads manifests only; no
plugin code is copied. Usage: python3 scripts/dump_bundled_plugins.py <src-hermes>"""
import os, shutil, sys

SRC = os.path.join(sys.argv[1], "plugins")
OUT = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "internal", "plugins", "data", "bundled")
shutil.rmtree(OUT, ignore_errors=True)
n = 0
for dp, dns, fns in os.walk(SRC):
    dns[:] = sorted(d for d in dns if not (d.startswith("__") and d.endswith("__")) and not d.startswith("."))
    for f in sorted(fns):
        if f in ("plugin.yaml", "plugin.yml", "plugin.json"):
            rel = os.path.relpath(os.path.join(dp, f), SRC)
            os.makedirs(os.path.join(OUT, os.path.dirname(rel)), exist_ok=True)
            shutil.copyfile(os.path.join(dp, f), os.path.join(OUT, rel))
            n += 1
print(n, "manifests ->", OUT)
