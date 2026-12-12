"""Extract public labels, redaction expressions and offline parity fixtures from v0.23.6."""
import builtins
import json
import os
import re
import subprocess
import sys
import tempfile
from contextlib import chdir
from pathlib import Path
from unittest.mock import patch

src = Path(os.environ["HERMES_SRC"]).resolve()
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
sys.dont_write_bytecode = True
root = Path(__file__).resolve().parents[2]
golden = root / "testdata/golden/diagnostics.json"

with tempfile.TemporaryDirectory() as temp, chdir(temp), patch.dict(os.environ, {"HOME":temp, "HERMES_HOME":temp, "NO_COLOR":"1"}, clear=True):
    from hermes_cli import debug as dbg, debug_redaction as support, debug_summary as summary, dump
    def write(path, data):
        path.write_text(json.dumps(data, ensure_ascii=False, indent=2)+"\n")
    patterns = {n:[p.pattern,int(p.flags)] for n,p in vars(support).items() if n.startswith("_") and n.endswith("_RE") and isinstance(p,re.Pattern)}
    write(root/"internal/redact/data/debug_patterns.json", dict(patterns=patterns, params=sorted(support._SENSITIVE_URL_PARAM_NAMES), unavailable=support.REDACTION_UNAVAILABLE))
    modules = set(summary._KNOWN_LOGGER_ROOTS)
    exceptions = {n for n,c in vars(builtins).items() if isinstance(c,type) and issubclass(c,BaseException)}
    for package in sorted(summary._KNOWN_LOGGER_ROOTS):
        resolved = summary._resolve_module(package)
        file = resolved and resolved[1]
        if not file or not file.is_file():
            continue
        base = file.parent
        files = sorted(base.rglob("*.py")) if file.name == "__init__.py" else [file]
        for path in files:
            if not path.resolve().is_relative_to(base.resolve()):
                continue
            parts = list(path.relative_to(base).with_suffix("").parts)
            if parts[-1] == "__init__" or file.name != "__init__.py":
                parts.pop()
            if not all(p.isidentifier() and p.isascii() for p in parts):
                continue
            prefix = package
            for part in parts:
                prefix += "." + part
                modules.add(prefix)
            for name in summary._module_names(path):
                if re.fullmatch("[A-Z][A-Za-z0-9]{0,60}(?:Error|Exception|Timeout)", name):
                    exceptions.add(prefix+"."+name)
    write(root/"internal/diagnostics/catalog.json", dict(
        Usage=dbg._DEBUG_USAGE, Redaction=dbg._REDACTION_BANNER, Public=dbg._PRIVACY_NOTICE,
        Private=dbg._NOUS_PRIVACY_NOTICE, LogsHint=dbg._FULL_LOGS_HINT, ClientLogs=dbg._CLIENT_SIDE_LOGS,
        Summary=summary.PUBLIC_SUMMARY_BANNER, Modules=sorted(modules), Exceptions=sorted(exceptions),
        Keys=dump._API_KEYS, Platforms=list(dump._PLATFORM_ENV_VARS.items()), Fields=dump._INTERESTING_PATHS,
        Routes=dump._FALLBACK_DEBUG_FIELDS, LogNames=dbg._REPORT_LOGS, Full=dbg._FULL_LOGS,
    ))
    examples=[
        "hello admin@example.org user@1000.service foo.bar@example.invalid",
        "see http://a:pw@example.invalid/path?api_key=opaque123&safe=one#privateKey=opaque456",
        "https://example.invalid?a=%3FauthToken%3Dopaque123%26b%3Dhi",
        "https://example.invalid?a=%253Faccess_token%253Dopaque123%2526b%253Dhi",
        "X-Api-Key: Basic pass:phrase112\\nAuthorization: Bearer abc.def.ghi",
        '{"Authorization":"Bearer abcde1234", "Cookie":"opaque123"}',
        "script --password opaque123 --api-key=opaque456",
        "script --header X-Api-Key Basic opaque123",
        "['--header', 'Authorization', 'Basic', 'opaque123']",
        '["--refresh_token", "opaque123"]',
        "Basic abcd1234==x and Bearer abcd1234==x",
        "Bearer realm=example Basic HTTP",
        "2026-12-05 09:01:10 WARNING [abcd123] agent.runner: ValueError: retry",
        "no secrets here",
    ]
    logtext=("2026-01-01 00:12:00 INFO agent: example\n"
             "2026-01-01 00:13:00 ERROR [fake] agent.private: HTTP 403 httpx.ReadTimeout\n"
             "2026-01-01 00:14:00 WARNING unknown.bot: status_code=502 ValueError\n"
             "2026-01-01 00:14:00 WARNING gateway.run: user@whatever.org\n"
             "MyOwnError: private event\n")
    logs=Path(temp)/"logs"
    logs.mkdir()
    (logs/"agent.log").write_text(logtext)
    fake={"model":{"provider":"fixture","default":"untrusted","other":2},"tools":{"agent":True},"custom_name":"opaque","toolsets":["hermes-cli","unknown"],"platforms":{}}
    from hermes_cli.config_defaults import DEFAULT_CONFIG
    write(golden,dict(redaction=[[text,support.redact_debug_support_text(text)] for text in examples],shape=summary._config_shape(fake,DEFAULT_CONFIG),config=fake,toolsets=summary._toolset_names(fake),log=logtext,section=summary._log_section(200)))
