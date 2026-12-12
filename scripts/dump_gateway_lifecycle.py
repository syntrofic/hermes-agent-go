"""Extract gateway service action transcripts without importing a service manager.

Run with the upstream checkout directory as the sole argument. Only the named
function bodies are compiled. All process, ownership and controller dependencies
are fakes, and the only file that can be touched is a temporary definition.
"""
import ast
from contextlib import redirect_stdout
import io
import json
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
from types import SimpleNamespace


def load(source, names, env):
    tree = ast.parse(source.read_text(encoding="utf-8"), filename=str(source))
    tree.body = [node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name in names]
    assert {node.name for node in tree.body} == names
    assert not any(isinstance(node, (ast.Import, ast.ImportFrom)) for node in ast.walk(tree))
    exec(compile(tree, str(source), "exec"), env)


class Unloaded(Exception):
    pass


def noop(*args, **kwargs):
    pass


def capture(source, platform, system, verb, state):
    calls = []
    mac = platform == "darwin"
    label = "ai.hermes.gateway-work" if mac else "hermes-gateway-work"
    domain = "gui/501"
    with TemporaryDirectory() as tmp:
        unit = Path(tmp) / "gateway.unit"
        if state != "missing":
            unit.touch()

        def run(args, **kwargs):
            calls.append(" ".join(args).replace(str(unit), "<UNIT>"))
            if state == "unloaded" and len(calls) == 1:
                raise Unloaded()

        def systemctl(args, system, **kwargs):
            run((["systemctl"] if system else ["systemctl", "--user"]) + args)

        facade = SimpleNamespace(
            get_launchd_plist_path=lambda: unit, get_launchd_label=lambda: label,
            _launchd_domain=lambda: domain, refresh_launchd_plist_if_needed=noop,
            _mark_planned_stop=noop, _wait_for_gateway_exit=noop, _CAPTURE_TEXT={},
            _clear_launchd_unsupported_marker=noop, _prepare_service_launcher=noop,
            generate_launchd_plist=lambda: "dummy",
            _launchctl_bootstrap=lambda dom, path, *a, **kw: run(["launchctl", "bootstrap", dom, str(path)]),
        )
        env = {
            "__builtins__": {"print": print, "bool": bool, "str": str},
            "Path": Path, "_gw": lambda: facade,
            "gateway_service_owner": SimpleNamespace(
                refuse_foreign_launchd_plist=noop, refuse_foreign_systemd_unit=noop, refuse_service_write=noop,
            ),
            "subprocess": SimpleNamespace(run=run, CalledProcessError=Unloaded),
            "get_launchd_label": facade.get_launchd_label, "_launchd_domain": facade._launchd_domain,
            "_launchd_error_indicates_unloaded": lambda e: isinstance(e, Unloaded),
            "_systemd_scope_preamble": lambda verb, scope, **kw: scope,
            "_run_systemctl": systemctl, "_sync_hermes_home_from_systemd_unit": noop,
            "get_service_name": lambda: label, "get_systemd_unit_path": lambda **kw: unit,
            "_systemd_unit_belongs_to_current_home": lambda scope: True,
            "_mark_planned_stop": noop, "refresh_systemd_unit_if_needed": noop,
        }
        name = ("launchd_" if mac else "systemd_") + verb
        if mac:
            load(source / "gateway_launchd.py", {name, "_launchd_ok", "_launchctl_kickstart_current",
                                                 "_launchd_bootstrap_and_kickstart"}, env)
        else:
            load(source / "gateway.py", {name, "_service_scope_label"}, env)
        text = io.StringIO()
        with redirect_stdout(text):
            if mac:
                env[name]()
            else:
                env[name](system=system)
        return dict(platform=platform, system=system, verb=verb, state=state, calls=calls,
                    installed=unit.exists(), stdout=text.getvalue().replace(str(unit), "<UNIT>"))


if __name__ == "__main__":
    src = Path(sys.argv[1]).resolve() / "hermes_cli"
    data = [capture(src, platform, system, verb, "installed")
            for platform, system in (("linux", False), ("linux", True), ("darwin", False))
            for verb in ("start", "stop", "uninstall")]
    data += [capture(src, "darwin", False, "start", state) for state in ("missing", "unloaded")]
    dest = Path(__file__).resolve().parents[1] / "internal/gateway/testdata/service_lifecycle.json"
    dest.parent.mkdir(exist_ok=True)
    dest.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
