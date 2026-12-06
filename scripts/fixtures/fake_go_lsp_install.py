#!/usr/bin/env python3
"""Local-only stand-in for `go install <pkg>` writing GOBIN/<bin>."""
from __future__ import annotations
import os, sys
from pathlib import Path

def main(argv):
    if len(argv) < 3 or argv[1] != "install":
        print("fake-go: only install supported", file=sys.stderr)
        return 1
    gobin = os.environ.get("GOBIN")
    if not gobin:
        print("fake-go: GOBIN unset", file=sys.stderr)
        return 1
    pkg = argv[2]
    # golang.org/x/tools/gopls@v0.24.0 → gopls
    bin_name = "gopls" if "gopls" in pkg else pkg.rsplit("/", 1)[-1].split("@")[0]
    Path(gobin).mkdir(parents=True, exist_ok=True)
    p = Path(gobin) / bin_name
    p.write_text("#!/bin/sh\necho TESTONLY-fake-gopls\n", encoding="utf-8")
    p.chmod(0o755)
    return 0

if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
