#!/usr/bin/env python3
"""Record official utils.files.atomic_roundtrip_yaml_save (ruamel round-trip merge) outputs.

Input: scripts/rtwrite_cases.json [{"name", "src" (null = no file), "state" (JSON object)}].
Output: testdata/golden/rtwrite/cases.json with "want" text. Run with the oracle venv from src-hermes.
"""
import json, os, sys, tempfile
os.environ["HERMES_HOME"] = tempfile.mkdtemp()
from utils.files import atomic_roundtrip_yaml_save
cases = json.load(open(sys.argv[1]))
for c in cases:
    d = tempfile.mkdtemp(dir=os.environ["HERMES_HOME"]); p = os.path.join(d, "config.yaml")
    if c["src"] is not None:
        open(p, "w", encoding="utf-8").write(c["src"])
    atomic_roundtrip_yaml_save(p, c["state"], extra_content_on_create="#EXTRA\n")
    c["want"] = open(p, encoding="utf-8").read()
json.dump(cases, open(sys.argv[2], "w"), indent=1, ensure_ascii=False)
print(len(cases), "cases")
