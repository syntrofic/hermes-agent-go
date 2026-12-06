#!/usr/bin/env python3
"""Record official v0.23.6 RFC 8628 polling (hermes_cli.auth_device_flow._poll_device_token_generic)
against scripted token-endpoint responses with a fake clock: the sleep schedule and the outcome.
Usage: oracle/venv/bin/python scripts/oracle_oauth_device_poll.py <src-hermes> <out.json>"""
import json, sys, os, tempfile
sys.path.insert(0, sys.argv[1])
t = tempfile.mkdtemp(); os.environ["HOME"] = t; os.environ["HERMES_HOME"] = t + "/.hermes"
import httpx
from hermes_cli import auth_device_flow as D

J = lambda s, body, h=None: {"status": s, "headers": h or {}, "body": json.dumps(body)}
T = lambda s, body, h=None: {"status": s, "headers": h or {}, "body": body}
OK = J(200, {"access_token": "TESTONLY-at", "refresh_token": "TESTONLY-rt", "expires_in": 3600})
cases = [
    ("immediate", 600, 5, [OK]),
    ("pending_then_ok", 600, 5, [J(400, {"error": "authorization_pending"})] * 3 + [OK]),
    ("slow_down_grows", 600, 5, [J(400, {"error": "slow_down"})] * 3 + [J(400, {"error": "authorization_pending"}), OK]),
    ("slow_down_cap", 600, 29, [J(400, {"error": "slow_down"})] * 3 + [OK]),
    ("edge_503_backoff", 600, 1, [T(503, "<html>down</html>")] * 5 + [OK]),
    ("edge_retry_after", 600, 2, [T(429, "busy", {"Retry-After": "7"}), T(429, "busy", {"Retry-After": "1"}), T(502, "x", {"retry-after": "120"}), OK]),
    ("vercel_403", 600, 3, [T(403, "blocked", {"x-vercel-mitigated": "challenge"}), OK]),
    ("plain_403_non_json", 600, 3, [T(403, "forbidden")]),
    ("non_json_302", 600, 3, [T(302, "moved")]),
    ("access_denied", 600, 3, [J(400, {"error": "access_denied", "error_description": "nope"})]),
    ("empty_error_code", 600, 3, [J(400, {"foo": 1})]),
    ("missing_access_token", 600, 3, [J(200, {"token_type": "bearer"})]),
    ("expires_pending", 12, 5, [J(400, {"error": "authorization_pending"})] * 10),
    ("expires_during_outage", 20, 5, [T(500, "x")] * 10),
    ("expires_zero", 0, 5, [J(400, {"error": "authorization_pending"})] * 5),
]

class Clock:
    def __init__(self): self.t = 1000.0; self.sleeps = []
    def monotonic(self): return self.t
    def sleep(self, s): self.sleeps.append(round(s, 6)); self.t += s

out = []
for name, expires_in, interval, script in cases:
    clock = Clock(); D.time.monotonic = clock.monotonic; D.time.sleep = clock.sleep
    calls = []
    def post():
        i = min(len(calls), len(script) - 1); calls.append(clock.t); r = script[i]
        return httpx.Response(r["status"], headers=r["headers"], content=r["body"].encode(),
                              request=httpx.Request("POST", "http://auth.test/token"))
    def validate(p):
        if "access_token" not in p: raise ValueError("Token response did not include access_token")
    try:
        res = D._poll_device_token_generic(
            post, expires_in=expires_in, poll_interval=interval, validate_success=validate,
            on_non_json_error=lambda r: RuntimeError("Token endpoint returned a non-JSON error response"),
            on_error=lambda r, p: RuntimeError(f"error={p.get('error')!s} desc={p.get('error_description')!s}"),
            on_timeout=lambda: TimeoutError("device code expired"))
        outcome = {"payload": res}
    except Exception as e:
        cause = e.__cause__
        outcome = {"error": type(e).__name__, "message": str(e), "cause": None if cause is None else str(cause)}
    out.append({"name": name, "expires_in": expires_in, "interval": interval, "script": script,
                "posts": len(calls), "sleeps": clock.sleeps, **outcome})
json.dump(out, open(sys.argv[2], "w"), indent=1)
open(sys.argv[2], "a").write("\n")
