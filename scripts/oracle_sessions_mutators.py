#!/usr/bin/env python3
"""Record official v0.23.6 `hermes sessions` mutator behavior as goldens.

Builds a TESTONLY fixture state.db with the official writer, then runs each case on a fresh copy
in a throwaway HERMES_HOME and records stdout, exit code and a DB/file snapshot.
Usage: oracle/venv/bin/python scripts/oracle_sessions_mutators.py <src-hermes> <out-dir>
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
    def s(id, source="cli", title=None, parent=None, cfg=None, end=None, pinned=0, hidden=0, started=T0, msgs=0):
        c.execute("INSERT INTO sessions(id,source,title,title_source,parent_session_id,model_config,end_reason,ended_at,"
                  "pinned,hidden,started_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
                  (id, source, title, "user" if title else None, parent, json.dumps(cfg) if cfg else None, end,
                   started + 60 if end else None, pinned, hidden, started))
        for i in range(msgs):
            c.execute("INSERT INTO messages(session_id,role,content,timestamp) VALUES(?,?,?,?)",
                      (id, "user" if i % 2 == 0 else "assistant", f"TESTONLY message {i}", started + i))
        c.execute("UPDATE sessions SET message_count=(SELECT COUNT(*) FROM messages WHERE session_id=?) WHERE id=?", (id, id))
    s("s_alpha_0001", title="Alpha TESTONLY", msgs=2)
    s("s_beta_0002", pinned=1, msgs=1, started=T0 + 10)
    s("s_gamma_0003", parent="s_alpha_0001", cfg={"_delegate_from": "s_alpha_0001"}, msgs=1, started=T0 + 20)
    s("s_delta_0004", parent="s_alpha_0001", cfg={"_branched_from": "s_alpha_0001"}, msgs=1, started=T0 + 30)
    s("s_croot_0005", title="Comp TESTONLY", end="compression", msgs=2, started=T0 + 40)
    s("s_ctip_0006", parent="s_croot_0005", msgs=1, started=T0 + 50)
    s("s_tele_0007", source="telegram", msgs=1, started=T0 + 60)
    s("s_dup_a1", msgs=1, started=T0 + 70)
    s("s_dup_a2", msgs=1, started=T0 + 80)
    s("s_lease_0008", msgs=1, started=T0 + 90)
    c.execute("INSERT INTO session_turn_leases VALUES(?,?,?,?)", ("s_lease_0008", "TESTONLY-holder", T0, 4102444800.0))
    s("s_busy_0009", msgs=1, started=T0 + 100)
    c.execute("INSERT INTO session_admissions(admission_id,request_id,principal_id,target_session_id,lineage_json,"
              "payload_json,payload_digest,intent,status) VALUES('TESTONLY-adm','TESTONLY-req','TESTONLY-p',"
              "'s_busy_0009','[]','{}','TESTONLY-digest','queue','queued')")
    s("s_hidden_0010", hidden=1, msgs=1, started=T0 + 110)
    s("s_ghost_0011", title="Ghost TESTONLY", end="user_exit", started=T0 + 120)
    s("s_tool_0012", source="tool", pinned=1, msgs=1, started=T0 + 130)
    c.commit()
    c.execute("PRAGMA wal_checkpoint(TRUNCATE)")
    c.close()
    return db

CASES = [
    ("stats", ["sessions", "stats"], ""),
    ("pinned", ["sessions", "pinned"], ""),
    ("pinned_json", ["sessions", "pinned", "--json"], ""),
    ("pinned_source_tool", ["sessions", "pinned", "--source", "tool"], ""),
    ("pin_tip_lineage", ["sessions", "pin", "s_ctip_0006"], ""),
    ("pin_hidden", ["sessions", "pin", "s_hidden_0010"], ""),
    ("pin_prefix_and_missing", ["sessions", "pin", "s_alpha", "s_nope"], ""),
    ("pin_ambiguous", ["sessions", "pin", "s_dup"], ""),
    ("unpin", ["sessions", "unpin", "s_beta_0002"], ""),
    ("rename_ok", ["sessions", "rename", "s_alpha_0001", "New", "TESTONLY", "title"], ""),
    ("rename_whitespace", ["sessions", "rename", "s_alpha_0001", "  "], ""),
    ("rename_newline", ["sessions", "rename", "s_alpha_0001", "a\nb"], ""),
    ("rename_conflict", ["sessions", "rename", "s_beta_0002", "Alpha TESTONLY"], ""),
    ("rename_takes_ghost", ["sessions", "rename", "s_beta_0002", "Ghost TESTONLY"], ""),
    ("rename_takes_comp_ancestor", ["sessions", "rename", "s_ctip_0006", "Comp TESTONLY"], ""),
    ("rename_sanitize", ["sessions", "rename", "s_beta_0002", "a\u200bb   c\x07"], ""),
    ("rename_too_long", ["sessions", "rename", "s_beta_0002", "x" * 101], ""),
    ("rename_missing", ["sessions", "rename", "s_nope", "t"], ""),
    ("delete_yes_cascade", ["sessions", "delete", "s_alpha_0001", "--yes"], ""),
    ("delete_eof", ["sessions", "delete", "s_alpha_0001"], ""),
    ("delete_decline", ["sessions", "delete", "s_alpha_0001"], "n\n"),
    ("delete_confirm", ["sessions", "delete", "s_alpha_0001"], "y\n"),
    ("delete_pinned_prompt", ["sessions", "delete", "s_beta_0002"], "yes\n"),
    ("delete_pinned_yes", ["sessions", "delete", "s_beta_0002", "--yes"], ""),
    ("delete_lease", ["sessions", "delete", "s_lease_0008", "--yes"], ""),
    ("delete_busy", ["sessions", "delete", "s_busy_0009", "--yes"], ""),
    ("delete_comp_tip", ["sessions", "delete", "s_ctip_0006", "--yes"], ""),
    ("delete_missing", ["sessions", "delete", "s_nope", "--yes"], ""),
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
    c.close()
    files = sorted(os.listdir(os.path.join(home, "sessions"))) if os.path.isdir(os.path.join(home, "sessions")) else []
    return {"sessions": sessions, "state_meta_keys": meta, "leases": leases, "admissions": adm, "session_files": files}

with tempfile.TemporaryDirectory() as tmp:
    fixture = build_fixture(tmp)
    shutil.copy(fixture, os.path.join(OUT, "fixture.db"))
    out = []
    for name, argv, stdin in CASES:
        home = os.path.join(tmp, name)
        os.makedirs(os.path.join(home, "sessions"))
        shutil.copy(fixture, os.path.join(home, "state.db"))
        for sid in ("s_alpha_0001", "s_gamma_0003", "s_beta_0002"):
            open(os.path.join(home, "sessions", sid + ".jsonl"), "w").write("{}\n")
        open(os.path.join(home, "sessions", "session_s_alpha_0001.json"), "w").write("{}\n")
        code, so, se = run(home, argv, stdin)
        out.append({"name": name, "argv": argv, "stdin": stdin, "exit": code, "stdout": so, "snapshot": snapshot(home)})
        if se.strip():
            print(f"[{name}] stderr: {se.strip()[:300]}", file=sys.stderr)
    json.dump(out, open(os.path.join(OUT, "cases.json"), "w"), indent=1, ensure_ascii=False)
    print(len(out), "cases")
