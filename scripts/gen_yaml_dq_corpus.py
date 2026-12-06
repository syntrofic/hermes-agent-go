#!/usr/bin/env python3
"""Record official hermes_yaml.safe_dump output for strings that need double quotes (folding at
width 80, escapes). Usage: oracle/venv/bin/python scripts/gen_yaml_dq_corpus.py <src-hermes> <out.json>"""
import json, random, sys
sys.path.insert(0, sys.argv[1])
from hermes_yaml import safe_dump
rnd = random.Random(20261207)
atoms = ["word", "longerword", "x" * 30, "a", "\t", "\n", "\x07", "\x1b", "\x85", "\xa0", "\u2028", "\ufeff",
         "\U0001F600", "\x9f", "\x01", '"', "'", "\\", "é", "中文", "  ", " ", "\n ", "-", ":", "#"]
cases = []
for i in range(600):
    n = rnd.randint(1, 40)
    parts = [rnd.choice(atoms) if rnd.random() < 0.35 else rnd.choice(["lorem", "ipsum", "dolor", "sit", "amet", "consectetur"]) for _ in range(n)]
    s = "".join(p if rnd.random() < 0.5 else p + " " for p in parts)
    if not any(c in s for c in "\t\n\x07\x1b\x85\u2028\ufeff\x9f\x01"):
        s += "\n"
    for shape in ("map", "nested", "seq"):
        data = {"k": s} if shape == "map" else {"aa": {"bbb": s}} if shape == "nested" else {"l": [s, {"m": s}]}
        cases.append({"shape": shape, "s": s, "yaml": safe_dump(data, sort_keys=False)})
json.dump(cases, open(sys.argv[2], "w"), ensure_ascii=False, indent=0)
print(len(cases))
