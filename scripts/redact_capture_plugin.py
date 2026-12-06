"""pytest plugin: append every distinct redact_sensitive_text input to $REDACT_CAPTURE_OUT (JSONL).
Load with PYTEST_PLUGINS=redact_capture_plugin (not -p: hermes_cli parses -p as a profile)."""
import json, os, functools
_OUT = os.environ["REDACT_CAPTURE_OUT"]
_seen = set()
def pytest_configure(config):
    import agent.redact as r
    orig = r.redact_sensitive_text
    @functools.wraps(orig)
    def wrapper(text, **kw):
        if isinstance(text, str) and text and text not in _seen:
            _seen.add(text)
            with open(_OUT, "a") as f:
                f.write(json.dumps({"text": text, "kw": kw}) + "\n")
        return orig(text, **kw)
    r.redact_sensitive_text = wrapper
