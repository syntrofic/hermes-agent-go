#!/usr/bin/env python3
"""Record official split_command_line (POSIX: shlex.split) on a corpus for internal/proc.
Usage: oracle/venv/bin/python scripts/oracle_proc_shlex.py <src-hermes> <out.json>"""
import json, sys
sys.path.insert(0, sys.argv[1])
from hermes_cli._subprocess_compat import split_command_line
corpus = ["echo hi", "  a   b\tc\n d ", "'single quoted' x", '"double \\" q" y', '"keep \\n backslash"',
          "a\\ b c", "''", '""', "a''b", "x 'a b'\"c d\"e", "\\'", "back\\\\slash", "'unterminated", '"open',
          "trail\\", "", "   ", "C:\\Users\\me\\out.txt", "--flag=\"v w\" pos", "a#b # not comment",
          "caf\u00e9 \u65e5\u672c", "$HOME `cmd` ${X}", "a\\\nb", '"\\\\"', "'\\'"]
out = []
for s in corpus:
    try:
        out.append({"in": s, "want": split_command_line(s), "error": None})
    except ValueError as e:
        out.append({"in": s, "want": None, "error": str(e)})
json.dump(out, open(sys.argv[2], "w"), indent=1, ensure_ascii=False)
open(sys.argv[2], "a").write("\n")
