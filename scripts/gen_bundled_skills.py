#!/usr/bin/env python3
"""Refresh the bundled-skills payload embedded in the Go binary from the pinned official tree.

Copies <src-hermes>/skills (every git-tracked file, as the official wheel ships it) into
internal/skills/bundled/data/, records executable files in bundled/data_modes.json (go:embed drops
modes), and writes bundled/optional_index.json: per official optional skill its install path,
folder, frontmatter name and dir_hash, which is all tools.skills_sync._backfill_optional_provenance
needs. Usage: python3 scripts/gen_bundled_skills.py ../src-hermes"""
import hashlib, json, os, shutil, subprocess, sys
from pathlib import Path

src = Path(sys.argv[1]).resolve()
out = Path(__file__).resolve().parent.parent / "internal" / "skills" / "bundled"
data = out / "data"
if data.exists():
    shutil.rmtree(data)
files = subprocess.run(["git", "-C", str(src), "ls-files", "-z", "skills"], capture_output=True, check=True).stdout.split(b"\0")
execs = []
for f in sorted(x.decode() for x in files if x):
    p = src / f
    if p.is_symlink() or not p.is_file():
        raise SystemExit(f"unsupported entry {f}")
    rel = f[len("skills/"):]
    dst = data / rel
    dst.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(p, dst)
    if os.stat(p).st_mode & 0o111:
        execs.append(rel)
(out / "data_modes.json").write_text(json.dumps({"executable": execs}, indent=1) + "\n")

sys.path.insert(0, str(src))
os.environ.setdefault("HERMES_HOME", str(out / ".nohome"))
from tools.skill_usage import read_skill_name  # noqa: E402
from tools.skills_sync import dir_hash  # noqa: E402
from tools.skills_sync_optional import _iter_optional_skills  # noqa: E402
opt = src / "optional-skills"
index = []
for skill_md, d, install_path in _iter_optional_skills(opt, root_relative=False):
    index.append({"install_path": install_path, "folder": d.name,
                  "name": read_skill_name(skill_md, d.name), "dir_hash": dir_hash(d)})
(out / "optional_index.json").write_text(json.dumps(index, indent=1) + "\n")
print(len(files) - 1, "files,", len(execs), "executable,", len(index), "optional skills")
