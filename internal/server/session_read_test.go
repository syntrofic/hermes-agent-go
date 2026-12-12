package server

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestDashboardSessionRead(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr() + "/api/sessions/"
	if code, _ := get(t, base+"empty/count", nil); code != 401 {
		t.Fatal(code)
	}
	if code, _ := get(t, base+"empty/count", tokenHeader()); code != 503 {
		t.Fatal(code)
	}
	path := store.DefaultPath(os.Getenv("HERMES_HOME"))
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i, id := range []string{"orig", "continued", "branch", "tool", "empty", "rewound", "archived", "live"} {
		row := store.Session{ID: id, Source: "cli", StartedAt: float64(i + 1)}
		if i > 0 && i < 4 {
			row.ParentID = "orig"
		}
		if id == "tool" {
			row.Source = "tool"
		}
		if _, err := db.CreateSession(row); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SQL.Exec(`UPDATE sessions SET model_config='{"_branched_from":"orig"}' WHERE id='branch';
		UPDATE sessions SET ended_at=65 WHERE id IN ('empty','rewound','archived');
		UPDATE sessions SET archived=1 WHERE id='archived';
		INSERT INTO messages(session_id,role,content,timestamp,active,compacted) VALUES
		('rewound','user','archived item',1,0,1),('rewound','assistant','old answer',2,0,0);`); err != nil {
		t.Fatal(err)
	}
	check := func(endpoint string) map[string]any {
		t.Helper()
		code, b := get(t, base+endpoint, tokenHeader())
		var out map[string]any
		if code != 200 || json.Unmarshal(b, &out) != nil {
			t.Fatalf("%s: %d %.140s", endpoint, code, b)
		}
		return out
	}
	if got := check("empty/count")["count"]; got != float64(1) {
		t.Fatal(got)
	}
	if x := check("ori/latest-descendant"); x["changed"] != true || !reflect.DeepEqual(x["path"], []any{"orig", "continued"}) {
		t.Fatal(x)
	}
	if x := check("orig/mutation-snapshot"); x["exists"] != true || x["runtime_revision"] != float64(0) {
		t.Fatal(x)
	}
	if x := check("missing/mutation-snapshot"); x["exists"] != false || x["runtime_generation"] != nil {
		t.Fatal(x)
	}
	if x := check("rewound/export"); x["id"] != "rewound" || len(x["messages"].([]any)) != 2 || x["messages"].([]any)[0].(map[string]any)["content"] != "archived item" {
		t.Fatal(x)
	}
	for _, route := range []string{"missing/export", "missing/latest-descendant"} {
		if code, _ := get(t, base+route, tokenHeader()); code != 404 {
			t.Fatal(code)
		}
	}
}
