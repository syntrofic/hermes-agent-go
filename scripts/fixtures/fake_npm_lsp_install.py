#!/usr/bin/env python3
"""Local-only stand-in for `npm install --prefix <staging> …` used by hermes lsp install tests.
Never touches the network. Writes stub bins under <staging>/node_modules/.bin for known recipes.
"""
from __future__ import annotations

import os
import sys
from pathlib import Path

# Map npm package name (without version) → bin name(s) to create
BINS = {
    "pyright": ["pyright-langserver"],
    "typescript-language-server": ["typescript-language-server"],
    "yaml-language-server": ["yaml-language-server"],
    "bash-language-server": ["bash-language-server"],
    "svelte-language-server": ["svelteserver"],
    "intelephense": ["intelephense"],
    "dockerfile-language-server-nodejs": ["docker-langserver"],
    "@vue/language-server": ["vue-language-server"],
    "@astrojs/language-server": ["astro-ls"],
}


def main(argv: list[str]) -> int:
    # Expected: npm install --prefix STAGING --silent --no-fund --no-audit PKG [EXTRA…]
    if "install" not in argv:
        print("fake-npm: only install supported", file=sys.stderr)
        return 1
    try:
        i = argv.index("--prefix")
        staging = Path(argv[i + 1])
    except (ValueError, IndexError):
        print("fake-npm: missing --prefix", file=sys.stderr)
        return 1
    pkgs = []
    skip = { "--silent", "--no-fund", "--no-audit", "install", "--prefix"}
    i = 0
    while i < len(argv):
        a = argv[i]
        if a == "--prefix":
            i += 2
            continue
        if a in skip or a.endswith("npm") or a.endswith("fake_npm_lsp_install.py"):
            i += 1
            continue
        if a.startswith("-"):
            i += 1
            continue
        pkgs.append(a)
        i += 1
    bin_dir = staging / "node_modules" / ".bin"
    bin_dir.mkdir(parents=True, exist_ok=True)
    for pkg in pkgs:
        name = pkg.split("@")[0] if not pkg.startswith("@") else "@" + pkg[1:].split("@")[0]
        # scoped: @vue/language-server@2.2.12 → @vue/language-server
        if pkg.startswith("@"):
            parts = pkg.split("@")
            # ['', 'vue/language-server', '2.2.12'] or ['', 'vue/language-server']
            name = "@" + parts[1]
        else:
            name = pkg.split("@")[0]
        for b in BINS.get(name, []):
            path = bin_dir / b
            path.write_text("#!/bin/sh\necho TESTONLY-fake-lsp\n", encoding="utf-8")
            path.chmod(0o755)
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
