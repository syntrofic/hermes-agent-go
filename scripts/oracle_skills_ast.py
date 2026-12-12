"""Capture v0.23.6 static Python audit output without importing any fixture.

Usage: <oracle>/bin/python scripts/oracle_skills_ast.py ../src-hermes
"""
import json
import os
from pathlib import Path
import sys
import tempfile


def capture(root):
    from tools.skills_ast_audit import ast_scan_path, format_ast_report

    fixtures = {
        "main.py": (
            "\ufeffimport importlib, importlib.util as util\n"
            "from importlib.metadata import version\n"
            "import importlib_tools\n"
            "a = importlib.import_module('mypackage')\n"
            "b = getattr(a, key)\n"
            "c = obj.__dict__[key]\n"
            "d = __import__(variable)\n"
            "e = __import__('constant')\n"
            "f = getattr(a, 'constant')\n"
            "g = obj.__dict__['constant']\n"
            "h = getattr(module, name).__dict__[field]\n"
            "i = getattr(obj, True)\n"
            "j = obj.__dict__[1:2]\n"
        ),
        "helpers/nested.py": (
            "def lookup(name):\n"
            "    from importlib import import_module\n"
            "    return __import__(name)\n"
        ),
        "bad.py": "def broken(\n",
        "helpers/constant.py": "'getattr(a, key)'\n# import importlib\n",
        "helpers/ignored.txt": "import importlib\n",
        ".venv/ignored.py": "import importlib\n",
        "node_modules/ignored.py": "import importlib\n",
        "helpers/__pycache__/ignored.py": "import importlib\n",
        "helpers/venv/ignored.py": "import importlib\n",
    }
    for rel, source in fixtures.items():
        p = root / rel
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(source)
    found = ast_scan_path(root)
    return dict(fixtures=fixtures, findings=found, report=format_ast_report(found, "demo"))


if __name__ == "__main__":
    sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
    out = Path(__file__).resolve().parent.parent / "testdata/golden/oracle/skills_ast.json"
    with tempfile.TemporaryDirectory() as tmp:
        os.environ.clear()
        os.environ.update(HOME=tmp, HERMES_HOME=str(Path(tmp) / ".hermes"), PATH="/usr/bin:/bin")
        os.chdir(tmp)
        data = capture(Path(tmp) / "demo")
    out.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")
