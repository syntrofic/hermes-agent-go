#!/usr/bin/env python3
"""Generate scripts/oracle_suites/pairing.json (lane 06). Fake ids only."""
import hashlib, json, os

def entry(code, uid, name, age_min, salt="00112233445566778899aabbccddeeff"):
    h = hashlib.sha256(bytes.fromhex(salt) + code.encode()).hexdigest()
    return {"hash": h, "salt": salt, "user_id": uid, "user_name": name, "age": age_min}

def seed(dirrel, platform, entries):
    """setup line: write <dir>/<platform>-pending.json with created_at = now - age minutes."""
    js = json.dumps({k: v for k, v in entries.items()})
    py = ("import json,time,os;d=json.loads(%r);os.makedirs(%r,exist_ok=True);"
          "[v.__setitem__('created_at',time.time()-v.pop('age')*60-5) for v in d.values()];"
          "json.dump(d,open(%r,'w'))") % (js, dirrel, f"{dirrel}/{platform}-pending.json")
    return "python3 -c " + json.dumps(py)

def seed_raw(rel, obj):
    return "python3 -c " + json.dumps("import json,os;os.makedirs(os.path.dirname(%r) or '.',exist_ok=True);json.dump(%s,open(%r,'w'))" % (rel, json.dumps(obj), rel))

P = "platforms/pairing"
MASK = "approved_at|created_at|_lockout:.*"
def watch(*plats, extra=()):
    w = [P, "pairing"]
    for pl in plats:
        w += [f"jsonmask:{P}/{pl}-pending.json|{MASK}", f"jsonmask:{P}/{pl}-approved.json|{MASK}"]
    w += [f"jsonmask:{P}/_rate_limits.json|{MASK}"]
    return w + list(extra)

tg = {"a1b2c3d4e5f60718": entry("ABCD2345", "111", "alice", 3),
      "0123456789abcdef": entry("ZXCV6789", "222", "", 12)}
dc = {"fedcba9876543210": entry("QWER2345", "u-9", "bob the builder with a long name", 0)}
cases = []
def case(name, steps, setup=(), files=None, plats=("telegram",), extra=()):
    cases.append({"name": name, "files": files or {}, "setup": list(setup),
                  "steps": [{"argv": s} if isinstance(s, list) else s for s in steps],
                  "watch": watch(*plats, extra=extra)})

case("bare", [["pairing"]])
case("list_empty", [["pairing", "list"]])
case("list_pending_and_approved", [["pairing", "list"]],
     setup=[seed(P, "telegram", tg), seed(P, "discord", dc),
            seed_raw(f"{P}/slack-approved.json", {"U01": {"user_name": "carol", "approved_at": 1.0}, "U02": {"approved_at": 2.0}})],
     plats=("telegram", "discord", "slack"))
case("list_only_approved", [["pairing", "list"]],
     setup=[seed_raw(f"{P}/telegram-approved.json", {"42": {"user_name": "zed", "approved_at": 1.0}})])
case("list_legacy_and_expired", [["pairing", "list"]],
     setup=[seed(P, "telegram", {"plain": {"user_id": "7", "user_name": "old", "age": 5},
                                  "aaaaaaaaaaaaaaaa": entry("EXPR2345", "8", "late", 61)})])
case("approve_request_id", [["pairing", "approve", "Telegram", "A1B2C3D4E5F60718"], ["pairing", "list"]],
     setup=[seed(P, "telegram", tg)])
case("approve_code_spaced_lower", [["pairing", "approve", "telegram", "zxcv6789"], ["pairing", "list"]],
     setup=[seed(P, "telegram", tg)])
case("approve_code_named", [["pairing", "approve", "discord", " QWER2345 "]],
     setup=[seed(P, "discord", dc)], plats=("discord",))
case("approve_not_found", [["pairing", "approve", "telegram", "NOPE2345"]], setup=[seed(P, "telegram", tg)])
case("approve_missing_request_id", [["pairing", "approve", "telegram", "ffffffffffffffff"]], setup=[seed(P, "telegram", tg)])
case("approve_lockout", [["pairing", "approve", "telegram", "BAD00001"]] * 6, setup=[seed(P, "telegram", tg)])
case("approve_failures_reset", [["pairing", "approve", "telegram", "BAD00001"], ["pairing", "approve", "telegram", "ABCD2345"]],
     setup=[seed(P, "telegram", tg)])
case("approve_locked_request_id_ok", [["pairing", "approve", "telegram", "a1b2c3d4e5f60718"]],
     setup=[seed(P, "telegram", tg), "python3 -c " + json.dumps("import json,time;json.dump({'_lockout:telegram':time.time()+1800},open('%s/_rate_limits.json','w'))" % P)])
case("approve_locked_code", [["pairing", "approve", "telegram", "ABCD2345"]],
     setup=[seed(P, "telegram", tg), "python3 -c " + json.dumps("import json,time;json.dump({'_lockout:telegram':time.time()+1800},open('%s/_rate_limits.json','w'))" % P)])
case("approve_allowlist_sync", [["pairing", "approve", "telegram", "ABCD2345"], ["pairing", "revoke", "telegram", "111"]],
     setup=[seed(P, "telegram", tg)], files={".env": "TELEGRAM_ALLOWED_USERS=999,888\nOTHER=1\n"}, extra=[".env"])
case("approve_allowlist_star", [["pairing", "approve", "telegram", "ABCD2345"]],
     setup=[seed(P, "telegram", tg)], files={".env": "TELEGRAM_ALLOWED_USERS=*\n"}, extra=[".env"])
case("approve_no_allowlist", [["pairing", "approve", "telegram", "ABCD2345"]],
     setup=[seed(P, "telegram", tg)], files={".env": "OTHER=1\n"}, extra=[".env"])
case("whatsapp_normalize", [["pairing", "approve", "whatsapp", "WHAT2345"], ["pairing", "list"], ["pairing", "revoke", "whatsapp", "6012:47@s.whatsapp.net"]],
     setup=[seed(P, "whatsapp", {"1111222233334444": entry("WHAT2345", "+6012:47@s.whatsapp.net", "wa", 1)})],
     files={".env": "WHATSAPP_ALLOWED_USERS=777\n"}, plats=("whatsapp",), extra=[".env"])
case("revoke_found_with_pending", [["pairing", "revoke", "TELEGRAM", "111"], ["pairing", "list"]],
     setup=[seed(P, "telegram", tg), seed_raw(f"{P}/telegram-approved.json", {"111": {"user_name": "alice", "approved_at": 1.0}, "5": {"user_name": "", "approved_at": 1.0}})])
case("revoke_unreadable_pending", [["pairing", "revoke", "telegram", "5"]],
     setup=["mkdir -p %s && printf 'not json' > %s/telegram-pending.json" % (P, P),
            seed_raw(f"{P}/telegram-approved.json", {"5": {"user_name": "", "approved_at": 1.0}})])
case("revoke_missing", [["pairing", "revoke", "telegram", "404"]])
case("clear_pending", [["pairing", "clear-pending"], ["pairing", "clear-pending"], ["pairing", "list"]],
     setup=[seed(P, "telegram", tg), seed(P, "discord", dc)], plats=("telegram", "discord"))
case("legacy_dir_in_use", [["pairing", "list"], ["pairing", "approve", "telegram", "ABCD2345"]],
     setup=[seed("pairing", "telegram", tg)], extra=["jsonmask:pairing/telegram-approved.json|" + MASK, "jsonmask:pairing/telegram-pending.json|" + MASK])
case("split_dirs_merge", [["pairing", "list"]],
     setup=[seed_raw("pairing/telegram-approved.json", {"1": {"user_name": "legacy", "approved_at": 1.0}}),
            seed_raw(f"{P}/telegram-approved.json", {"2": {"user_name": "new", "approved_at": 2.0}})],
     extra=["jsonmask:pairing/telegram-approved.json|" + MASK])

out = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "oracle_suites", "pairing.json")
json.dump({"cases": cases}, open(out, "w"), indent=1)
print(len(cases), "cases ->", out)
