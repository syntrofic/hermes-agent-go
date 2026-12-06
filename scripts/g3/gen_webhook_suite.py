#!/usr/bin/env python3
"""Generate scripts/oracle_suites/webhook.json (lane 06). Fake secrets only (TESTONLY-...)."""
import json, os

EN = "platforms:\n  webhook:\n    enabled: true\n"
SUBS = "webhook_subscriptions.json"
W = ["jsonmask:%s|created_at" % SUBS]
SECRET_SCRUB = r"Secret: \S+ "
cases = []
def case(name, steps, files=None, watch=W, scrub=(), setup=(), copy=None):
    cases.append({"name": name, "files": files or {}, "setup": list(setup), "copy": copy or {},
                  "scrub": list(scrub), "watch": list(watch),
                  "steps": [{"argv": s} if isinstance(s, list) else s for s in steps]})

def subs(d):
    return json.dumps(d, indent=2)

S1 = "TESTONLY-secret-0123456789abcdef"
case("bare", [["webhook"]])
case("not_enabled", [["webhook", "list"]])
case("not_enabled_false", [["webhook", "subscribe", "x"]], files={"config.yaml": "platforms:\n  webhook:\n    enabled: false\n"})
case("list_empty", [["webhook", "list"], ["webhook", "ls"]], files={"config.yaml": EN})
case("subscribe_basic", [["webhook", "subscribe", "github-push", "--secret", S1], ["webhook", "list"]], files={"config.yaml": EN})
case("subscribe_short_secret", [["webhook", "add", "Short Name", "--secret", "TESTONLY-s"]], files={"config.yaml": EN})
case("subscribe_auto_secret", [["webhook", "subscribe", "auto"]], files={"config.yaml": EN},
     scrub=[SECRET_SCRUB], watch=["jsonmask:%s|created_at|secret" % SUBS])
case("subscribe_full", [["webhook", "subscribe", "full", "--secret", S1, "--prompt", "P" * 81, "--events", "push, pull_request",
                         "--description", "Full route", "--skills", "a, b", "--deliver", "telegram", "--deliver-chat-id", "-100123",
                         "--deliver-only", "--mirror-to-session", "--script", "filter.py", "--signature", "github"],
                        ["webhook", "list"]], files={"config.yaml": EN})
case("subscribe_prompt_80", [["webhook", "subscribe", "p80", "--secret", S1, "--prompt", "Q" * 80, "--signature", "linear"]], files={"config.yaml": EN})
case("update_keeps_secret_signature_disabled", [["webhook", "subscribe", "old", "--deliver", "discord"], ["webhook", "list"]],
     files={"config.yaml": EN, SUBS: subs({"old": {"description": "d", "events": [], "secret": S1, "prompt": "", "skills": [],
                                                    "deliver": "log", "enabled": False, "created_at": "2020-01-01T00:00:00Z"}})})
case("update_keeps_pin", [["webhook", "subscribe", "pinned", "--prompt", "hi"]],
     files={"config.yaml": EN, SUBS: subs({"pinned": {"secret": S1, "signature": "gitlab", "profile": "default"}})})
case("invalid_name", [["webhook", "subscribe", "-bad"], ["webhook", "subscribe", "Bad!"]], files={"config.yaml": EN})
case("unknown_target", [["webhook", "subscribe", "x", "--deliver", "telegram:123"], ["webhook", "subscribe", "x", "--deliver", "irc"],
                        ["webhook", "subscribe", "y", "--deliver", "weixin"], ["webhook", "subscribe", "z", "--deliver", "github_comment"]],
     files={"config.yaml": EN}, scrub=[SECRET_SCRUB], watch=["jsonmask:%s|created_at|secret" % SUBS])
case("deliver_only_log", [["webhook", "subscribe", "x", "--deliver-only"]], files={"config.yaml": EN})
case("deliver_only_cron", [["webhook", "subscribe", "x", "--deliver-only", "--deliver", "slack", "--cron-job", "j"]], files={"config.yaml": EN})
JOBS = json.dumps({"jobs": [{"id": "abc123def456", "name": "Nightly", "prompt": "p", "schedule": {"kind": "interval", "minutes": 60}},
                            {"id": "0000aaaa1111", "name": "dup", "prompt": "p", "schedule": {"kind": "interval", "minutes": 60}},
                            {"id": "2222bbbb3333", "name": "DUP", "prompt": "p", "schedule": {"kind": "interval", "minutes": 60}}]})
case("cron_job_found", [["webhook", "subscribe", "c1", "--secret", S1, "--cron-job", "nightly"], ["webhook", "subscribe", "c2", "--secret", S1, "--cron-job", "abc123def456"], ["webhook", "list"]],
     files={"config.yaml": EN, "cron/jobs.json": JOBS})
case("cron_job_missing", [["webhook", "subscribe", "c", "--cron-job", "nope"]], files={"config.yaml": EN, "cron/jobs.json": JOBS})
case("cron_job_ambiguous", [["webhook", "subscribe", "c", "--cron-job", "Dup"]], files={"config.yaml": EN, "cron/jobs.json": JOBS})
case("route_profile_missing", [["webhook", "subscribe", "r", "--route-profile", "ghost"], ["webhook", "subscribe", "r", "--route-profile", "Bad Name!"]],
     files={"config.yaml": EN})
case("route_profile_bind", [["webhook", "subscribe", "r", "--secret", S1, "--route-profile", "Work"],
                            ["webhook", "subscribe", "r", "--route-profile", "default", "--secret", S1],
                            ["webhook", "list"]],
     files={"config.yaml": EN, "profiles/work/config.yaml": "model:\n  default: x\n", "profiles/work/SOUL.md": "x\n"})
case("route_profile_rotate", [["webhook", "subscribe", "r", "--route-profile", "work"]],
     files={"config.yaml": EN, "profiles/work/config.yaml": "model:\n  default: x\n", "profiles/work/SOUL.md": "x\n",
            SUBS: subs({"r": {"secret": S1, "profile": "default", "signature": "generic"}})},
     scrub=[SECRET_SCRUB], watch=["jsonmask:%s|created_at|secret" % SUBS])
case("list_mixed", [["webhook", "list"]],
     files={"config.yaml": EN + "    extra:\n      host: '::'\n      port: 9001\n",
            SUBS: subs({"bad": {"deliver": "bogus", "events": ["a", "b c"], "skills": ["s1"], "prompt": "it's {x}",
                                "description": "", "deliver_only": True, "mirror_to_session": True, "script": "f.py", "cron_job": "j1"},
                        "noevents": {"description": "no events", "profile": "work"},
                        "emptydeliver": {"deliver": ""},
                        "nonstr": {"deliver": 5, "events": []}})})
case("host_display", [["webhook", "list"]],
     files={"config.yaml": EN + "    extra:\n      host: hooks.example\n      port: 7000\n", SUBS: subs({"a": {"secret": S1}})})
case("host_zero", [["webhook", "list"]],
     files={"config.yaml": EN + "    extra:\n      host: 0.0.0.0\n", SUBS: subs({"a": {"secret": S1}})})
case("remove", [["webhook", "remove", "Gone"], ["webhook", "rm", "keep"], ["webhook", "list"]],
     files={"config.yaml": EN, SUBS: subs({"keep": {"secret": S1}, "other": {"secret": S1}})})
case("corrupt_store", [["webhook", "list"], ["webhook", "subscribe", "n", "--secret", S1]], files={"config.yaml": EN, SUBS: "not json"})
case("test_missing", [["webhook", "test", "nope"]], files={"config.yaml": EN})
case("test_refused", [["webhook", "test", "a"]],
     files={"config.yaml": EN + "    extra:\n      host: localhost\n      port: 9\n", SUBS: subs({"a": {"secret": S1}})})
MOCK = {"mock.py": "scripts/g3/webhook_mock.py"}
for scheme in ("generic", "github", "gitlab", "linear", None):
    route = {"secret": S1}
    if scheme:
        route["signature"] = scheme
    case("test_send_%s" % (scheme or "unpinned"), [["webhook", "test", "a"]] if scheme != "github" else [["webhook", "test", "a", "--payload", "{\"ref\": \"main\"}"]],
         files={SUBS: subs({"a": route})}, copy=MOCK, setup=["python3 mock.py %s config.yaml >/dev/null 2>&1" % S1],
         scrub=[r"localhost:\d+"])
case("test_send_profile_500", [["webhook", "test", "w", "--payload", "not json"]],
     files={SUBS: subs({"w": {"secret": S1, "profile": "work"}})}, copy=MOCK,
     setup=["python3 mock.py %s config.yaml 500 >/dev/null 2>&1" % S1], scrub=[r"localhost:\d+"])

out = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "oracle_suites", "webhook.json")
json.dump({"cases": cases}, open(out, "w"), indent=1)
print(len(cases), "cases ->", out)
