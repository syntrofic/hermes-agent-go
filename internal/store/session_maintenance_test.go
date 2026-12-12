package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func maintenanceDB(t *testing.T) *DB {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HOME", dir)
	db, err := Open(DefaultPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSessionsOfflineJournal(t *testing.T) {
	db := maintenanceDB(t)
	path := db.Path
	db.Close()
	if mode, err := SetJournalMode(path, "delete", false); err != nil || mode != "wal" {
		t.Fatalf("downgrade from %q: %v", mode, err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "config.yaml"), []byte("database:\n  journal_mode: delete\n"), 0600); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
	if mode, err := journalHeader(path); err != nil || mode != "delete" {
		t.Fatalf("configured mode %q %v", mode, err)
	}
	if mode, err := SetJournalMode(path, "wal", false); err != nil || mode != "delete" {
		t.Fatalf("upgrade from %q: %v", mode, err)
	}
	again, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
	if mode, err := journalHeader(path); err != nil || mode != "wal" {
		t.Fatalf("unexpected live downgrade %q %v", mode, err)
	}
	bad := filepath.Join(filepath.Dir(path), "other.db")
	if err := os.WriteFile(bad, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := SetJournalMode(bad, "wal", true); err == nil || !strings.Contains(err.Error(), "not-a-database") {
		t.Fatalf("foreign header: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// The child inherits only the test database descriptor; it performs no I/O.
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sleep", "20")
	cmd.ExtraFiles = []*os.File{f}
	if err = cmd.Start(); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	for _, force := range []bool{false, true} {
		if _, err := SetJournalMode(path, "delete", force); err == nil || !strings.Contains(err.Error(), "other processes hold it open") {
			t.Fatalf("force=%t: %v", force, err)
		}
	}
}

func TestSessionsFTSResumeAndCompact(t *testing.T) {
	db := maintenanceDB(t)
	if err := db.withWrite(func(tx *sql.Tx) error {
		if err := dropFTSTriggers(tx); err != nil {
			return err
		}
		_, err := tx.Exec(`DROP TABLE messages_fts;
        DROP TABLE messages_fts_trigram;
        CREATE VIRTUAL TABLE messages_fts USING fts5(content,tool_name,tool_calls);
        CREATE VIRTUAL TABLE messages_fts_trigram USING fts5(content,tool_name,tool_calls,tokenize='trigram');
        INSERT INTO sessions(id,source,started_at) VALUES('sid','cli',1);
        WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<520)
        INSERT INTO messages(id,session_id,role,timestamp,content) SELECT i*5,'sid','user',i,'content'||i FROM seq;
        INSERT INTO messages(id,session_id,role,timestamp,content) VALUES(3000,'sid','tool',620,'hidden tool');
        INSERT INTO messages_fts(rowid,content) SELECT id,content FROM messages;`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err := Open(db.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if needed, err := db.FTSOptimizeAvailable(); err != nil || !needed {
		t.Fatalf("legacy: %t %v", needed, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err = db.OptimizeFTS(ctx, false, func(p OptimizeProgress) {
		if p.Phase == "backfill" && p.Indexed > 0 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if _, err = db.SQL.Exec(`UPDATE messages SET content='edited' WHERE id IN (5,2590);
        INSERT INTO messages(id,session_id,role,timestamp,content) VALUES(3001,'sid','user',621,'concurrent');`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.OptimizeFTS(context.Background(), false, nil); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if needed, err := db.FTSOptimizeAvailable(); err != nil || needed {
		t.Fatalf("finished: %t %v", needed, err)
	}
	for sql, want := range map[string]int{
		"SELECT COUNT(*) FROM messages":                                                       522,
		"SELECT COUNT(*) FROM messages_fts_docsize":                                           522,
		"SELECT COUNT(*) FROM messages_fts_trigram_docsize":                                   521,
		"SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH 'edited'":                 2,
		"SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH 'concurrent'":             1,
		"SELECT COUNT(*) FROM messages_fts_trigram WHERE messages_fts_trigram MATCH 'hidden'": 0,
		"SELECT COUNT(*) FROM sqlite_master WHERE name GLOB 'fts_v22_trash*'":                 0,
	} {
		var got int
		if err = db.SQL.QueryRow(sql).Scan(&got); err != nil || got != want {
			t.Errorf("%s got %d want %d err=%v", sql, got, want, err)
		}
	}
	if n, err := db.Vacuum(); err != nil || n != 2 {
		t.Fatalf("vacuum: %d %v", n, err)
	}
}

func TestSessionsPromptEpochAndRepairDrift(t *testing.T) {
	db := maintenanceDB(t)
	_, err := db.SQL.Exec(`INSERT INTO sessions(id,source,started_at,system_prompt,model_config,tool_names) VALUES
        ('sid','cli',1,'cached','{"extra":true}','["skill_manage"]')`)
	if err != nil {
		t.Fatal(err)
	}
	turn, err := db.BeginResumeTurn("sid")
	if err != nil {
		t.Fatal(err)
	}
	defer turn.Release()
	findings, _, err := db.PromptRepairs("")
	if err != nil || len(findings) != 1 {
		t.Fatalf("findings: %v %v", findings, err)
	}
	for _, sample := range []struct {
		fresh, want string
		refresh     bool
	}{
		{"new", "cached", false}, {"after", "after", true}, {"again", "after", false},
	} {
		if sample.refresh {
			target, count, epoch, err := db.RequestPromptRefresh("sid")
			if err != nil || target != "sid" || count != 1 || epoch != 1 {
				t.Fatalf("refresh: %q %d %d %v", target, count, epoch, err)
			}
		}
		if got, err := turn.SystemPrompt(sample.fresh); err != nil || got != sample.want {
			t.Fatalf("got %q want %q err=%v", got, sample.want, err)
		}
	}
	if err = db.ClearPrompts(findings); err == nil {
		t.Fatal("cleared a changed prompt")
	}
	var cfg string
	if err = db.SQL.QueryRow("SELECT model_config FROM sessions WHERE id='sid'").Scan(&cfg); err != nil || cfg != `{"extra":true,"prompt_refresh_epoch":1}` {
		t.Fatalf("model config %q %v", cfg, err)
	}
}

func TestSessionsRepairSnapshot(t *testing.T) {
	db := maintenanceDB(t)
	path := db.Path
	if _, err := db.SQL.Exec(`INSERT INTO sessions(id,source,started_at) VALUES('sentinel','cli',1);
      INSERT INTO messages(session_id,role,content,timestamp) VALUES('sentinel','user','keep',2);`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	report, err := CheckSessionStore(path)
	if err != nil || report.Reason != "" {
		t.Fatalf("healthy probe: %#v %v", report, err)
	}
	raw, err := offlineSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec("ALTER TABLE sessions DROP COLUMN prompt_cache_clock"); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	report, err = CheckSessionStore(path)
	if err != nil || !report.Drift || !strings.Contains(report.Reason, "prompt_cache_clock") {
		t.Fatalf("drift probe: %#v %v", report, err)
	}
	repaired, err := RepairSessionStore(path, report, true)
	if err != nil || repaired.Strategy != "reconcile_declarative_schema" || repaired.Sessions != 1 || repaired.Backup == "" {
		t.Fatalf("repair: %#v %v", repaired, err)
	}
	for _, file := range []string{path, repaired.Backup} {
		state, err := CheckSessionStore(file)
		if err != nil || state.Drift != (file != path) {
			t.Fatalf("drift after repair %s: %#v %v", file, state, err)
		}
		reader, err := OpenReadOnly(file)
		if err != nil {
			t.Fatal(err)
		}
		var kept int
		err = reader.SQL.QueryRow("SELECT count(*) FROM messages WHERE content='keep'").Scan(&kept)
		reader.Close()
		if err != nil || kept != 1 {
			t.Fatalf("history not preserved: %d %v", kept, err)
		}
	}
	raw, err = offlineSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec("DROP TABLE messages"); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	report, err = CheckSessionStore(path)
	if err != nil || report.Reason == "" {
		t.Fatalf("missing table probe: %#v %v", report, err)
	}
	if _, err = RepairSessionStore(path, report, false); err == nil {
		t.Fatal("replaced missing canonical history")
	}
}

func TestSessionsMoveProfilesGuarded(t *testing.T) {
	src := maintenanceDB(t)
	dst := maintenanceDB(t)
	_, err := src.SQL.Exec(`INSERT INTO system_prompts(hash,prompt) VALUES('s','prompt'),('t','["skill_manage"]');
    INSERT INTO sessions(id,source,started_at,session_key,parent_session_id,title,system_prompt_hash,tool_names) VALUES
    ('p','telegram',1,'agent:work:telegram:dm:123',NULL,'chat','s','t'),
    ('c','telegram',2,'agent:work:telegram:dm:123','p','branch',NULL,NULL);
    INSERT INTO messages(session_id,role,content,timestamp,active) VALUES ('c','user','hidden',3,0),('c','user','active',4,1);
    INSERT INTO session_model_usage(session_id,model,input_tokens) VALUES ('c','mock',13);`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = dst.SQL.Exec("INSERT INTO sessions(id,source,started_at,title) VALUES('target','cli',1,'chat')"); err != nil {
		t.Fatal(err)
	}
	rows, err := src.ProfileSessions()
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows %#v %v", rows, err)
	}
	moves := []*ProfileMove{{Session: rows[1], Profile: "work"}, {Session: rows[0], Profile: "work"}}
	snap, err := ProfileRepairSnapshot(filepath.Dir(src.Path))
	if err != nil {
		t.Fatal(err)
	}
	if err = src.MoveProfileSessions(dst, moves); err != nil {
		t.Fatalf("move: %v", err)
	}
	for _, m := range moves {
		if !m.Moved || m.Status != "imported" {
			t.Fatalf("move result: %#v", m)
		}
	}
	backup, err := OpenReadOnly(filepath.Join(filepath.Dir(src.Path), "state-snapshots", snap, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	for db, n := range map[*DB]int{backup: 2, src: 0, dst: 2} {
		var got int
		if err = db.SQL.QueryRow("SELECT count(*) FROM messages").Scan(&got); err != nil || got != n {
			t.Fatalf("messages: %d want %d %v", got, n, err)
		}
	}
	var title, prompt, pin, parent string
	var tokens int
	if err = dst.SQL.QueryRow(`SELECT p.title,a.prompt,b.prompt,c.parent_session_id,u.input_tokens FROM sessions p JOIN system_prompts a ON a.hash=p.system_prompt_hash JOIN system_prompts b ON b.hash=p.tool_names JOIN sessions c ON c.parent_session_id=p.id JOIN session_model_usage u ON u.session_id=c.id WHERE p.id='p'`).Scan(&title, &prompt, &pin, &parent, &tokens); err != nil || title != "chat (p)" || prompt != "prompt" || pin != `["skill_manage"]` || parent != "p" || tokens != 13 {
		t.Fatalf("state: %q %q %q %q %d %v", title, prompt, pin, parent, tokens, err)
	}
	if _, err = src.SQL.Exec(`INSERT INTO sessions(id,source,started_at,session_key) VALUES ('c','telegram',3,'agent:work:telegram:dm:123');
        INSERT INTO messages(session_id,role,content,timestamp) VALUES('c','user','different',4);`); err != nil {
		t.Fatal(err)
	}
	moved := &ProfileMove{Session: rows[1], Profile: "work"}
	if err = src.MoveProfileSessions(dst, []*ProfileMove{moved}); err != nil || moved.Moved || moved.Status != "copied_incomplete" {
		t.Fatalf("collision: %#v %v", moved, err)
	}
}
