#!/usr/bin/env python3
"""Dump rich's cell-width table (unicode_version="auto") to internal/rich/cells.json.
Run with the oracle venv: oracle/venv/bin/python scripts/dump_rich_cells.py internal/rich/cells.json"""
import json, sys, rich
from rich.cells import load_cell_table
t = load_cell_table("auto")
json.dump({"rich": rich.__version__ if hasattr(rich, "__version__") else "", "widths": [list(x) for x in t.widths],
           "narrow_to_wide": sorted(ord(c) for c in t.narrow_to_wide)}, open(sys.argv[1], "w"))
print(len(t.widths))
