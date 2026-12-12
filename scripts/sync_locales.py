#!/usr/bin/env python3
"""Copy the pinned message catalogs and measure upstream rendering per language."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parents[1] / "internal/locales"
src = Path(os.environ["HERMES_SRC"]).resolve()
commit = "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
assert subprocess.check_output(["git","-C",src,"rev-parse","HEAD"], text=True).strip() == commit

def emit(rel, data):
    target = root / rel
    if isinstance(data, (dict, list)):
        data = (json.dumps(data, indent=2, sort_keys=True, ensure_ascii=False) + "\n").encode()
    if "--check" in sys.argv:
        if not target.is_file() or target.read_bytes() != data:
            raise SystemExit(f"Drift in {target}")
    else:
        target.parent.mkdir(exist_ok=True, parents=True)
        target.write_bytes(data)

def digest(messages):
    h = hashlib.sha256()
    for k, v in sorted(messages.items()):
        h.update(k.encode() + b"\0" + v.encode() + b"\0")
    return h.hexdigest()

paths = subprocess.check_output(["git","-C",src,"ls-tree","-r","--name-only",commit,"locales"], text=True).splitlines()
for path in paths:
    emit("data/"+Path(path).name,subprocess.check_output(["git","-C",src,"show",commit+":"+path]))
with tempfile.TemporaryDirectory() as tmp:
    os.chdir(tmp)
    os.environ.update(HOME=tmp,HERMES_HOME=tmp,HERMES_LANG="en",HERMES_BUNDLED_LOCALES=str(src / "locales"))
    sys.path.insert(0,str(src))
    from agent import i18n
    from agent.i18n_layers import SURFACES

    options=i18n.language_options()
    emit("metadata.json", {"aliases":i18n._LANGUAGE_ALIASES,"options":options})
    hashes={}
    for lang in i18n.supported_languages():
        for surface in SURFACES:
            hashes[lang+"."+surface]=digest(i18n.surface_catalog(lang,surface))
        hashes[lang+".render"]=digest(i18n._load_bundled(lang))
    emit("testdata/catalog_hashes.json",hashes)
    print(f"{len(paths)} source files, {len(options)} languages, {len(hashes)} catalog comparisons")
