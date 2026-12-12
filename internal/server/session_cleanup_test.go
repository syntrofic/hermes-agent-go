package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func dashboardSessionCall(t *testing.T, s *Server, method, path, body string, token bool, want int) map[string]any {
	t.Helper()
	req, e := http.NewRequest(method, "http://"+s.Addr()+path, strings.NewReader(body))
	if e != nil {
		t.Fatal(e)
	}
	if token {
		req.Header.Set(SessionHeaderName, fixtureToken)
	}
	req.Header.Set("Content-Type", "application/json")
	res, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	b, e := io.ReadAll(res.Body)
	var reply map[string]any
	if e != nil || res.StatusCode != want || json.Unmarshal(b, &reply) != nil {
		t.Fatalf("%s %s %d wanted %d %.260s", method, path, res.StatusCode, want, b)
	}
	return reply
}
func setupDashboardRows(t *testing.T, home, sql string) *store.DB {
	t.Helper()
	db, e := store.Open(store.DefaultPath(home))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	if _, e = db.SQL.Exec(sql); e != nil {
		t.Fatal(e)
	}
	return db
}

func TestDashboardSessionCleanup(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	db := setupDashboardRows(t, home, `INSERT INTO sessions(id,source,started_at,ended_at,end_reason) VALUES
 ('base','cli',1,2,'compression'),('tip','cli',2,3,'stop'),('stale','cli',2,3,'stop'),
 ('other','cli',3,4,'stop'),('running','cli',4,NULL,NULL),('archive','cli',4,5,'stop'),
 ('kept','cli',6,7,'stop'),('protected','cli',8,9,'stop');
 UPDATE sessions SET parent_session_id='base' WHERE id IN ('tip','stale');
 UPDATE sessions SET archived=1,profile_name='saved' WHERE id='archive';
 INSERT INTO messages(session_id,role,content,timestamp,active,compacted) VALUES('kept','user','soft archived',1,0,1);
 INSERT INTO compression_locks VALUES('protected','in progress',1,9999999999);`)
	const prefix = "/api/sessions/"
	dashboardSessionCall(t, srv, "POST", prefix+"bulk-delete", `{"ids":["base"]}`, false, 401)
	dashboardSessionCall(t, srv, "POST", prefix+"bulk-delete", `{"ids":[`+strings.Repeat(`"a",`, 500)+`"b"]}`, true, 400)
	lock, e := store.ReserveDashboardMaintenance(home)
	if e != nil {
		t.Fatal(e)
	}
	dashboardSessionCall(t, srv, "POST", prefix+"bulk-delete", `{"ids":["base"]}`, true, 409)
	lock.Close()
	for _, want := range []float64{7, 0} {
		row := dashboardSessionCall(t, srv, "POST", prefix+"owner-backfill", "{}", true, 200)
		if row["stamped"] != want || row["profile"] != "default" {
			t.Fatal(row)
		}
	}
	out := dashboardSessionCall(t, srv, "POST", prefix+"bulk-delete", `{"ids":["tip","tip","missing","protected"]}`, true, 200)
	if out["deleted"] != 1.0 || len(out["skipped_active"].([]any)) != 1 {
		t.Fatal(out)
	}
	out = dashboardSessionCall(t, srv, "DELETE", prefix+"empty", "", true, 200)
	if out["deleted"] != 1.0 {
		t.Fatal(out)
	}
	var count int
	if e := db.SQL.QueryRow("SELECT COUNT(*) FROM sessions WHERE id IN ('running','kept','protected') OR (id='archive' AND profile_name='saved')").Scan(&count); e != nil || count != 4 {
		t.Fatalf("%d %v", count, e)
	}
}

func TestDashboardSessionPrunePreview(t *testing.T) {
	srv := startLoopback(t)
	h := os.Getenv("HERMES_HOME")
	setupDashboardRows(t, h, `INSERT INTO sessions(id,source,started_at,ended_at,message_count) VALUES
 ('recent','cli',4102444800,4102444900,2),('old','telegram',1,2,2),('pinned','cli',1,2,1),('live','cli',1,NULL,3);
 UPDATE sessions SET pinned=1 WHERE id='pinned';`)
	const path = "/api/sessions/prune"
	dashboardSessionCall(t, srv, "POST", path, `{"older_than_days":0}`, true, 400)
	preview := dashboardSessionCall(t, srv, "POST", path, `{"dry_run":true}`, true, 200)
	if preview["matched"] != 1.0 || preview["oldest_started_at"] != 1.0 {
		t.Fatal(preview)
	}
	preview = dashboardSessionCall(t, srv, "POST", path, `{"dry_run":true,"source":"cli"}`, true, 200)
	if preview["matched"] != 1.0 || preview["skipped_open"] != 1.0 || preview["oldest_started_at"] != 4102444800.0 {
		t.Fatal(preview)
	}
	setupDashboardRows(t, filepath.Join(h, "profiles", "second"), "SELECT 1")
	dashboardSessionCall(t, srv, "POST", path, `{"source":"cli"}`, true, 400)
	out := dashboardSessionCall(t, srv, "POST", path, `{"profile":"default","source":"cli"}`, true, 200)
	if out["removed"] != 1.0 {
		t.Fatal(out)
	}
}

func TestDashboardProfileSessions(t *testing.T) {
	srv := startLoopback(t)
	home := os.Getenv("HERMES_HOME")
	setupDashboardRows(t, home, `INSERT INTO sessions(id,source,started_at,ended_at,message_count,input_tokens,output_tokens) VALUES ('primary','cli',1,3,1,5,6);
 INSERT INTO messages(session_id,role,content,timestamp) VALUES
 ('primary','tool','{"output":"https://github.com/org/repo/pull/1"}',2),
 ('primary','tool','{"output":"https://github.com/org/repo/pull/72"}',3),
 ('primary','tool','{"output":"see https://github.com/org/repo/pull/99"}',4);`)
	second := filepath.Join(home, "profiles", "second")
	setupDashboardRows(t, second, `INSERT INTO sessions(id,source,started_at,ended_at,message_count,input_tokens,output_tokens) VALUES ('secondary','cron',100,105,3,4,6);`)
	const path = "/api/profiles/sessions"
	dashboardSessionCall(t, srv, "GET", path, "", false, 401)
	page := dashboardSessionCall(t, srv, "GET", path+"?limit=200", "", true, 200)
	if page["total"] != 2.0 || page["sessions"].([]any)[0].(map[string]any)["profile"] != "second" {
		t.Fatal(page)
	}
	out := dashboardSessionCall(t, srv, "GET", path+"/sidebar?recents_profile=second", "", true, 200)
	rec := out["recents"].(map[string]any)
	if len(rec["sessions"].([]any)) != 1 || len(rec["profiles_usage"].(map[string]any)) != 1 || rec["profiles_usage"].(map[string]any)["second"].(map[string]any)["tokens"] != 10.0 {
		t.Fatal(out)
	}
	pr := dashboardSessionCall(t, srv, "POST", path+"/pull-requests", `{"ids":["primary","primary","missing"]}`, true, 200)
	if len(pr["scanned"].([]any)) != 2 || pr["pull_requests"].(map[string]any)["primary"].(map[string]any)["number"] != 72.0 {
		t.Fatal(pr)
	}
	tree := dashboardSessionCall(t, srv, "GET", "/api/profiles/projects/tree", "", true, 200)
	if len(tree["errors"].([]any)) != 0 || len(tree["projects"].([]any)) == 0 {
		t.Fatal(tree)
	}
	for _, dir := range []string{home, second} {
		if _, e := os.Stat(filepath.Join(dir, "projects.db")); !os.IsNotExist(e) {
			t.Fatal("read created projects.db")
		}
	}
}
