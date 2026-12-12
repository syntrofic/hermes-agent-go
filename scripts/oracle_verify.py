"""Record --detect-only output without invoking a project's commands."""
import contextlib
from io import StringIO
import json
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
from types import SimpleNamespace
from unittest.mock import patch


def run():
    from hermes_cli.verify_cmd import run_verify_command

    fixtures = [
        {"package.json": '{"scripts":{"start":"x","dev":"vite --port 3055","test":"check","lint":"y","build":"build","typecheck":"x"},"dependencies":{"vite":"*"}}', "pnpm-lock.yaml": ""},
        {"package.json": '{"scripts":{"dev":"PORT=5011 x"},"devDependencies":{"next":"*","vite":"*"}}', "yarn.lock": "", "go.mod": ""},
        {"package.json": '{"scripts":{"dev":"x"},"dependencies":{"@sveltejs/kit":"*"}}', "bun.lockb": ""},
        {"package.json": "{}", "pyproject.toml": "yes"},
        {"package.json": "bad", "manage.py": "", "pyproject.toml": "project", "uv.lock": ""},
        {"requirements.txt": "fastapi\n", "app.py": "", "tests/test.txt": ""},
        {"pyproject.toml": "flask", "main.py": "", "poetry.lock": ""},
        {"setup.py": "", "Pipfile.lock": ""},
        {"requirements.txt": "a\n"},
        {"go.mod": "module example.test/demo", "main.go": ""},
        {"Cargo.toml": "", "src/main.rs": ""},
        {"pom.xml": ""},
        {"build.gradle.kts": "", "gradlew": ""},
        {"Makefile": "build: init\nsetup:\ntest:\nrun:\ncheck:\nlint:\n"},
        {"Makefile": ""},
        {"compose.yaml": "services: {}"},
        {"go.mod": "", ".hermes/environment.json": '{"appKind":"custom","appLabel":" test ","testCommands":[" fake ",false," "],"startPort":"8090","readiness_path":"bad"}'},
        {"go.mod": "", ".hermes/environment.json": '{"recipe":{"name":"示例","startCommand":"run","build":"cmd","port":70000}}'},
        {".hermes/environment.json": "{bad", "Cargo.toml": ""},
    ]
    output = []
    for files in fixtures:
        with TemporaryDirectory() as root:
            for name, body in files.items():
                path = Path(root) / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(body)
            args = SimpleNamespace(path=root, json=True, port=None, save=False, detect_only=True)
            with contextlib.redirect_stdout(StringIO()) as out:
                assert run_verify_command(args) == 0
            output.append({"files": files, "output": out.getvalue()})
    Path("testdata/golden/oracle/verify.json").write_text(json.dumps(output, ensure_ascii=False, indent=2) + "\n")


if __name__ == "__main__":
    sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
    with TemporaryDirectory() as home, patch.dict("os.environ", {"HOME": home, "HERMES_HOME": home, "PATH": "/usr/bin:/bin"}, clear=True), \
            patch("socket.socket.connect", side_effect=AssertionError("offline only")):
        run()
