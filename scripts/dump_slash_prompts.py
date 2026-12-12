#!/usr/bin/env python3
"""Extract slash prompt text and golden digests from v0.23.6."""
import hashlib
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
    from agent.plan_prompt import build_plan_prompt
    from agent.learn_prompt import build_learn_prompt
    from hermes_cli.init_command import build_init_prompt
    note, work, content = "@@NOTE@@", "@@WORK@@", "@@EXISTING@@"

    def capture(path, text, existing):
        result = {
            "plan": build_plan_prompt(text),
            "learn": build_learn_prompt(text),
            "init": build_init_prompt(path, extra=text),
            "merge": build_init_prompt(path, existing_file=existing, extra=text),
        }
        if text:
            result.update({k + "_default": v for k, v in capture(path, "", existing).items()})
        return result

    patterns = capture(work, note, content)
    reference = capture("/workspace/测试", "  review\nthen write  ", "# Local\n@@NOTE@@")
    digests = {k: hashlib.sha256(v.encode()).hexdigest() for k, v in reference.items()}
    for key in ["plan", "learn"]:
        primary = patterns[key]
        prefix, suffix = primary.split(note)
        fallback = patterns.pop(key + "_default")
        assert fallback.startswith(prefix.removesuffix("Task to plan:\n") if key == "plan" else prefix)
        prefix = os.path.commonprefix([prefix, fallback])
        patterns[key] = prefix + "@@REQUEST@@" + suffix
        patterns[key + "_request"] = primary[len(prefix):len(primary)-len(suffix)]
        patterns[key + "_empty"] = fallback[len(prefix):len(fallback)-len(suffix)]
    for k in ("init", "merge"):
        base = patterns.pop(k + "_default")
        suffix = patterns[k].removeprefix(base)
        assert suffix != patterns[k]
        patterns[k] = base
        assert patterns.setdefault("notes", suffix) == suffix
    base = ROOT / "internal/slash"
    for path, obj in [(base / "prompts.json", patterns), (base / "testdata/prompt_sha256.json", digests)]:
        data = json.dumps(obj, indent=1, ensure_ascii=False, sort_keys=True) + "\n"
        if "--check" in sys.argv:
            if path.read_text() != data:
                raise SystemExit(f"Drift in {path}")
        else:
            path.parent.mkdir(exist_ok=True, parents=True)
            path.write_text(data)
    print(len(digests), "slash prompt reference cases")
