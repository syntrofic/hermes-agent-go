"""Capture plugin skill cases via a real Hermes v0.23.6 plugin manager.

Usage: <oracle>/bin/python scripts/oracle_plugin_skills.py ../src-hermes testdata/golden/oracle/plugin_skills.json
"""
import json
import os
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch


def record(home):
    from hermes_cli import plugins
    from hermes_cli.agent_plugins import PLUGIN_SCHEMA_V1
    from hermes_cli.plugins_manifest import _portable_data_namespace
    from tools.skills_tool import skill_view, skills_list
    from tools.skill_manager_tool import skill_manage

    fixtures, cases = {}, []

    def add(path, text):
        fixtures[path] = text
        target = home / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text)

    def capture(fn, **args):
        result = json.loads(fn(**args))
        cases.append({"tool": fn.__name__, "args": args, "result": result})

    config = {"plugins": {"enabled": ["orbit.demo", "foo.bar", "foo-bar"], "disabled": ["disabled"]},
              "skills": {"disabled": ["orbit-demo:hidden"]}}
    add("config.yaml", json.dumps(config))
    for name, bare in [("orbit.demo", "run"), ("orbit.demo", "sibling"), ("orbit.demo", "hidden"),
                       ("foo.bar", "workflow"), ("foo-bar", "workflow"), ("disabled", "hidden")]:
        root = f"plugins/{name}"
        add(f"{root}/plugin.json", json.dumps({"$schema": PLUGIN_SCHEMA_V1, "name": name}))
        add(f"{root}/skills/{bare}/SKILL.md",
            f"---\nname: {bare}\ndescription: {name} {bare}.\n---\nBody of {name} {bare}.\n"
            "Folder \x24{HERMES_SKILL_DIR}. Session \x24{HERMES_SESSION_ID}.\n")
    add("plugins/orbit.demo/skills/run/references/notes.md", "\ufeffRêf. 例.\n")
    add("plugins/orbit.demo/skills/run/assets/nested/test.txt", "data\n")
    add("plugins/orbit.demo/skills/run/scripts/example.sh", "echo example\n")
    add("skills/acme/local/SKILL.md", "---\nname: local\ndescription: Local skill\n---\n# Local\n")
    bundled = home / "bundled"
    bundled.mkdir()
    with patch.object(plugins, "get_bundled_plugins_dir", return_value=bundled):
        plugins._reset_plugin_managers_for_tests()
        pm = plugins.get_plugin_manager()
        pm.discover_and_load(force=True)
        assert "orbit-demo:run" in pm._plugin_skills, pm.list_plugins()
        for name in ["orbit-demo:run", "plugin:orbit-demo:run", _portable_data_namespace("orbit.demo") + ":run",
                     "orbit-demo:hidden", "orbit-demo:absent", "disabled:hidden", "bad ns:foo",
                     "acme:../bad", "C:\\test", "foo-bar:workflow",
                     *(_portable_data_namespace(n) + ":workflow" for n in ["foo.bar", "foo-bar"])]:
            capture(skill_view, name=name, task_id="unit-session")
        for file_path in ["references/notes.md", "assets/nested/test.txt", "references", "missing",
                          "../secret", "references/../scripts/example.sh"]:
            capture(skill_view, name="orbit-demo:run", file_path=file_path)
        for args in [{}, {"category": "plugin"}, {"category": "acme"}, {"category": "none"}]:
            capture(skills_list, **args)
        for args in [{"action": "edit", "content": "x"}, {"action": "delete"}, {"action": "create", "content": "x"},
                     {"action": "patch", "old_string": "x", "new_string": "y"},
                     {"action": "write_file", "file_path": "references/a", "file_content": "x"},
                     {"action": "", "operations": [{"action": "delete"}]},
                     {"action": "", "operations": [{"action": "patch", "old_string": "x", "new_string": "y"}]}]:
            capture(skill_manage, name="orbit-demo:run", **args)
    return {"files": fixtures, "cases": cases}


if __name__ == "__main__":
    sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
    out = Path(sys.argv[2]).resolve()
    with tempfile.TemporaryDirectory() as tmp:
        home = Path(tmp).resolve() / ".hermes"
        os.environ.clear()
        os.environ.update(HOME=tmp, HERMES_HOME=str(home), PATH="/usr/bin:/bin")
        os.chdir(tmp)
        data = record(home)
    out.write_text(json.dumps(data, ensure_ascii=False, indent=2).replace(str(home), "<PROFILE>") + "\n")
