#!/usr/bin/env python3
"""Record official v0.23.6 `hermes sessions prune|archive` behavior as goldens.

Builds a TESTONLY fixture state.db with the official writer, then runs each case on a fresh copy
in a throwaway HERMES_HOME and records stdout, exit code and a DB/file snapshot.
Usage: oracle/venv/bin/python scripts/oracle_sessions_prune.py <src-hermes> <out-dir>
Never point this at a real ~/.hermes.
"""
import json, os, shutil, sqlite3, subprocess, sys, tempfile

SRC, OUT = sys.argv[1], sys.argv[2]
HERMES = os.path.join(os.path.dirname(sys.executable), "hermes")
os.makedirs(OUT, exist_ok=True)
T0 = 1614859200.0  # 2021-03-04 12:00:00 UTC

def run(home, argv, stdin=""):
    env = {"PATH": os.environ["PATH"], "HOME": home, "HERMES_HOME": home, "TZ": "UTC", "LANG": "C.UTF-8",
           "NO_COLOR": "1", "TERM": "dumb"}
    p = subprocess.run([HERMES, *argv], input=stdin, capture_output=True, text=True, env=env, cwd=SRC, timeout=120)
    return p.returncode, p.stdout, p.stderr

def build_fixture(path_dir):
    home = os.path.join(path_dir, "init")
    os.makedirs(home)
    run(home, ["sessions", "rename", "TESTONLY-init", "x"])  # a writer creates the official schema
    db = os.path.join(home, "state.db")
    c = sqlite3.connect(db)
    def s(id, source="cli", title=None, parent=None, end="user_exit", pinned=0, archived=0, started=T0, msgs=0,
          model=None, **extra):
        cols = {"id": id, "source": source, "title": title, "parent_session_id": parent, "end_reason": end,
                "ended_at": started + 60 if end else None, "pinned": pinned, "archived": archived,
                "started_at": started, "model": model, **extra}
        c.execute(f"INSERT INTO sessions({','.join(cols)}) VALUES({','.join('?' * len(cols))})", list(cols.values()))
        for i in range(msgs):
            c.execute("INSERT INTO messages(session_id,role,content,timestamp) VALUES(?,?,?,?)",
                      (id, "user" if i % 2 == 0 else "assistant", f"TESTONLY message {i}", started + i))
        c.execute("UPDATE sessions SET message_count=(SELECT COUNT(*) FROM messages WHERE session_id=?) WHERE id=?", (id, id))
    s("e_old_cli_01", title="Old CLI TESTONLY", msgs=2, model="anthropic/claude-sonnet-4")
    s("e_old_tg_02", source="telegram", msgs=1, started=T0 + 1000)
    s("e_pinned_03", pinned=1, msgs=1, started=T0 + 2000)
    s("e_arch_04", archived=1, msgs=1, started=T0 + 3000)
    s("open_05", end=None, msgs=1, started=T0 + 4000)
    s("c_root_06", title="Comp TESTONLY", end="compression", msgs=2, started=T0 + 5000)
    s("c_tip_07", parent="c_root_06", msgs=1, started=T0 + 5100)
    s("c_root2_08", end="compression", msgs=1, started=T0 + 6000)
    s("c_tip2_09", parent="c_root2_08", end=None, msgs=1, started=T0 + 6100)
    s("e_new_10", msgs=3, started=T0 + 400 * 86400, model="gpt-5")
    s("e_cost_11", msgs=1, started=T0 + 7000, actual_cost_usd=2.5, input_tokens=600, output_tokens=400,
      tool_call_count=3, billing_provider="OpenRouter", git_branch="feature/x", cwd="/tmp/proj/sub",
      user_id="u1", chat_id="c1", chat_type="dm")
    s("e_botchat_12", title="Bot Chat", msgs=1, started=T0 + 8000)
    s("e_lease_13", msgs=1, started=T0 + 9000)
    c.execute("INSERT INTO session_turn_leases VALUES(?,?,?,?)", ("e_lease_13", "TESTONLY-holder", T0, 4102444800.0))
    s("e_busy_14", msgs=1, started=T0 + 10000)
    c.execute("INSERT INTO session_admissions(admission_id,request_id,principal_id,target_session_id,lineage_json,"
              "payload_json,payload_digest,intent,status) VALUES('TESTONLY-adm','TESTONLY-req','TESTONLY-p',"
              "'e_busy_14','[]','{}','TESTONLY-digest','queue','queued')")
    s("k_never_15", source="telegram", end=None, started=T0 + 11000, session_key="agent:main:telegram:dm:1")
    c.execute("INSERT INTO gateway_routing(scope,session_key,entry_json,updated_at) VALUES('', ?, ?, ?)",
              ("agent:main:telegram:dm:1", json.dumps({"session_id": "k_never_15"}), T0))
    s("k_used_16", source="telegram", end=None, started=T0 + 12000, session_key="agent:main:telegram:dm:2", msgs=1)
    for i in range(17):
        s(f"bulk_{i:02d}", source="cron", title=f"Cron run {i} with a long title that gets clipped TESTONLY",
          msgs=i % 3, started=T0 + 20000 + i * 10, model="openrouter/meta/llama-3.1-405b-instruct-long-name")
    c.commit()
    c.execute("PRAGMA wal_checkpoint(TRUNCATE)")
    c.close()
    return db

CASES = [
    ("prune_dry_before", ["sessions", "prune", "--before", "2021-03-04 14:00", "--dry-run"], ""),
    ("prune_yes_before", ["sessions", "prune", "--before", "2021-03-04 14:00", "--yes"], ""),
    ("prune_bare_yes", ["sessions", "prune", "--yes"], ""),
    ("prune_source_dry", ["sessions", "prune", "--source", "telegram", "--dry-run"], ""),
    ("prune_cron_eof", ["sessions", "prune", "--source", "cron"], ""),
    ("prune_cron_confirm", ["sessions", "prune", "--source", "cron"], "y\n"),
    ("prune_cron_decline", ["sessions", "prune", "--source", "cron"], "n\n"),
    ("prune_include_pinned_archived", ["sessions", "prune", "--source", "cli", "--include-pinned", "--include-archived", "--yes"], ""),
    ("prune_combo_dry", ["sessions", "prune", "--title", "old", "--model", "SONNET", "--min-messages", "1", "--max-messages", "5", "--dry-run"], ""),
    ("prune_cost_dry", ["sessions", "prune", "--min-cost", "1", "--max-cost", "3.5", "--provider", "openrouter", "--branch", "feat",
                        "--cwd", "/tmp/proj/", "--user", "u1", "--chat-id", "c1", "--chat-type", "dm", "--min-tokens", "10",
                        "--max-tokens", "5000", "--min-tool-calls", "1", "--max-tool-calls", "9", "--dry-run"], ""),
    ("prune_bad_time", ["sessions", "prune", "--older-than", "bogus"], ""),
    ("prune_empty_window", ["sessions", "prune", "--after", "2021-05-01", "--before", "2021-04-01"], ""),
    ("prune_iso_tz", ["sessions", "prune", "--before", "2021-03-04T12:30:00+00:00", "--dry-run"], ""),
    ("prune_no_match", ["sessions", "prune", "--source", "nope"], ""),
    ("prune_lease_busy_yes", ["sessions", "prune", "--after", "2021-03-04 14:25", "--before", "2021-03-04 15:00", "--yes"], ""),
    ("archive_refuse", ["sessions", "archive"], ""),
    ("archive_refuse_zero", ["sessions", "archive", "--min-messages", "0"], ""),
    ("archive_dry", ["sessions", "archive", "--before", "2022-01-01", "--dry-run"], ""),
    ("archive_yes", ["sessions", "archive", "--before", "2022-01-01", "--yes"], ""),
    ("archive_include_open", ["sessions", "archive", "--source", "cli", "--include-open", "--yes"], ""),
    ("archive_open_note", ["sessions", "archive", "--source", "cli", "--dry-run"], ""),
    ("archive_confirm", ["sessions", "archive", "--source", "telegram"], "yes\n"),
    ("never_active_dry", ["sessions", "prune", "--never-active", "--dry-run"], ""),
    ("never_active_yes", ["sessions", "prune", "--never-active", "--yes"], ""),
    ("never_active_bad", ["sessions", "prune", "--never-active", "--older-than", "xx"], ""),
    ("never_active_none", ["sessions", "prune", "--never-active", "--older-than", "100000"], ""),
    ("never_active_half", ["sessions", "prune", "--never-active", "--older-than", "1.5w", "--dry-run"], ""),
    ("never_active_eof", ["sessions", "prune", "--never-active"], ""),
    ("never_active_decline", ["sessions", "prune", "--never-active"], "no\n"),
]

def snapshot(home):
    c = sqlite3.connect(os.path.join(home, "state.db"))
    c.row_factory = sqlite3.Row
    sessions = [dict(r) for r in c.execute(
        "SELECT id,title,title_source,pinned,hidden,archived,parent_session_id,message_count,"
        "(SELECT COUNT(*) FROM messages m WHERE m.session_id=sessions.id) AS rows FROM sessions ORDER BY id")]
    meta = sorted(r[0] for r in c.execute("SELECT key FROM state_meta WHERE key LIKE 'gateway.%'"))
    leases = [r[0] for r in c.execute("SELECT conversation_id FROM session_turn_leases ORDER BY 1")]
    adm = [r[0] for r in c.execute("SELECT admission_id FROM session_admissions ORDER BY 1")]
    routing = [r[0] for r in c.execute("SELECT session_key FROM gateway_routing ORDER BY 1")]
    c.close()
    files = sorted(os.listdir(os.path.join(home, "sessions"))) if os.path.isdir(os.path.join(home, "sessions")) else []
    return {"sessions": sessions, "state_meta_keys": meta, "leases": leases, "admissions": adm, "routing": routing,
            "session_files": files}

FILES = ("e_old_cli_01.jsonl", "c_root_06.jsonl", "bulk_00.jsonl", "session_e_old_tg_02.json", "k_never_15.json")

with tempfile.TemporaryDirectory() as tmp:
    fixture = build_fixture(tmp)
    shutil.copy(fixture, os.path.join(OUT, "fixture.db"))
    out = []
    for name, argv, stdin in CASES:
        home = os.path.join(tmp, name)
        os.makedirs(os.path.join(home, "sessions"))
        shutil.copy(fixture, os.path.join(home, "state.db"))
        for n in FILES:
            open(os.path.join(home, "sessions", n), "w").write("{}\n")
        code, so, se = run(home, argv, stdin)
        out.append({"name": name, "argv": argv, "stdin": stdin, "exit": code, "stdout": so, "snapshot": snapshot(home)})
        if se.strip():
            print(f"[{name}] stderr: {se.strip()[:300]}", file=sys.stderr)
    json.dump({"files": FILES, "cases": out}, open(os.path.join(OUT, "cases.json"), "w"), indent=1, ensure_ascii=False)
    print(len(out), "cases")
