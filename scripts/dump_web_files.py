#!/usr/bin/env python3
"""Extract file preview mappings and offline fixtures from v0.23.6."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
src = Path(os.environ.get("HERMES_SRC", ROOT / "src-hermes")).resolve()
if subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() != "a6d60eda2aa6d0bf59189a79647ca8e35600a141":
    raise SystemExit("Expected Hermes v0.23.6")
with tempfile.TemporaryDirectory() as d:
    os.chdir(d)
    os.environ.update(HOME=d, HERMES_HOME=str(Path(d) / ".hermes"), HERMES_LANG="en")
    sys.path.insert(0, str(src))
    import asyncio
    from starlette.requests import Request
    from hermes_cli.web_routers import files as f
    suffixes = set(f._FS_PREVIEW_LANGUAGE_BY_EXT) | set(f._FS_MIME_TYPES) | {'.md','.mdx','.txt','.pdf','.go','.csv','.toml','.yaml','.yml','.mjs','.jsonl','.zip','.js','.py','.html','.css','.ts','.xml','.sh','.svg','.json','.sql','.wasm'}
    props = dict(
        languages=f._FS_PREVIEW_LANGUAGE_BY_EXT,
        mime={x: f._fs_mime_type(Path("a"+x)) for x in sorted(suffixes)},
        hidden=sorted(f._FS_READDIR_HIDDEN),
        sensitive=sorted(f._SENSITIVE_MANAGED_FILE_BASENAMES),
        sequences=sorted(set(f._SENSITIVE_MANAGED_DIR_PARTS + f._SENSITIVE_MANAGED_DIR_SEQUENCES)),
    )
    req = Request(dict(type="http", method="GET", headers=[], query_string=b"", path="/api/fs/read-text"))
    async def fixtures():
        out = {}
        base = Path.cwd()
        for name,text in [('readme.md','a\n正文'),('x.go','package main\n'),('foo','a\x00b'),('a.ts','let n = 1'),('space here.txt','\ufefftest\n'),('x.html','<h1>Example</h1>')]:
            p=base / name
            p.write_text(text)
            res=await f.fs_read_text(path=str(p),request=req)
            res['path']=name
            out[name]=res
        return out
    root=ROOT / 'internal/server'
    for path,obj in [(root / 'fs_metadata.json',props),(root / 'testdata/fs_preview.json',asyncio.run(fixtures()))]:
        data=json.dumps(obj,sort_keys=True,ensure_ascii=False,indent=1)+"\n"
        if '--check' in sys.argv:
            if path.read_text()!=data:raise SystemExit(f"Drift in {path}")
        else:
            path.parent.mkdir(exist_ok=True,parents=True)
            path.write_text(data)

    from hermes_cli.web_models import ManagedDirectoryCreate, ManagedFileUpload, ManagedFileDelete
    def stable(v):
        if isinstance(v, dict):
            return {k:stable(x) for k,x in v.items() if k!='mtime'}
        if isinstance(v, list):
            return [stable(x) for x in v]
        if isinstance(v,str):
            return v.replace(str(managed),'<root>')
        return v
    managed=Path.cwd() / "managed"
    os.environ["HERMES_DASHBOARD_FILES_ROOT"]=str(managed)
    ops=[
        f.create_managed_directory(ManagedDirectoryCreate(path="sub"),req),
        f.upload_managed_file(ManagedFileUpload(path="sub/value.txt",data_url="data:text/plain;base64,SGVsbG8="),req),
        f.list_managed_files(req, "sub"),
        json.loads(f.read_managed_file(req, "sub/value.txt").body),
        f.delete_managed_file(ManagedFileDelete(path="sub/value.txt"),req),
    ]
    path=root / 'testdata/managed_files.json'
    data=json.dumps(stable(ops),sort_keys=True,ensure_ascii=False,indent=1)+"\n"
    if '--check' in sys.argv:
        if path.read_text()!=data:raise SystemExit(f"Drift in {path}")
    else:
        path.write_text(data)
