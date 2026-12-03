package store

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type masterRow struct {
	Type string `json:"type"`
	Name string `json:"name"`
	Tbl  string `json:"tbl"`
	SQL  string `json:"sql"`
}

func isFTSShadow(name string) bool {
	for _, p := range []string{
		"messages_fts_data", "messages_fts_idx", "messages_fts_docsize", "messages_fts_config",
		"messages_fts_trigram_data", "messages_fts_trigram_idx", "messages_fts_trigram_docsize", "messages_fts_trigram_config",
	} {
		if name == p {
			return true
		}
	}
	return false
}

func normSQL(s string) string {
	s = strings.TrimSpace(s)
	s = regexp.MustCompile(`\s+`).ReplaceAllString(s, " ")
	return s
}

func TestSchemaMatchesOfficialMaster(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	ver, err := db.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if ver != SchemaVersion {
		t.Errorf("schema_version=%d want %d", ver, SchemaVersion)
	}

	f, err := os.Open("../../testdata/golden/state_db_master.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := map[string]masterRow{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var r masterRow
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		want[r.Type+"\t"+r.Name] = r
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}

	got := map[string]masterRow{}
	rows, err := db.SQL.Query(`SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var typ, name, tbl string
		var sqlStmt sql.NullString
		if err := rows.Scan(&typ, &name, &tbl, &sqlStmt); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(name, "sqlite_") {
			continue
		}
		got[typ+"\t"+name] = masterRow{Type: typ, Name: name, Tbl: tbl, SQL: sqlStmt.String}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	var missing, extra []string
	for k := range want {
		if _, ok := got[k]; !ok {
			missing = append(missing, k)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			extra = append(extra, k)
		}
	}
	if len(missing) != 0 || len(extra) != 0 {
		t.Errorf("object set mismatch missing=%v extra=%v (got %d want %d)", missing, extra, len(got), len(want))
	}

	var sqlMismatches int
	for k, w := range want {
		g, ok := got[k]
		if !ok {
			continue
		}
		if isFTSShadow(w.Name) {
			continue // shadow-table SQL is SQLite-internal and may differ by engine
		}
		if normSQL(g.SQL) != normSQL(w.SQL) {
			sqlMismatches++
			if sqlMismatches <= 8 {
				t.Errorf("sql %s\n got: %s\nwant: %s", k, normSQL(g.SQL), normSQL(w.SQL))
			}
		}
	}
	if sqlMismatches > 8 {
		t.Errorf("... %d more sql mismatches", sqlMismatches-8)
	}
	t.Logf("schema objects: got=%d want=%d sql_mismatches=%d (shadow sql ignored)", len(got), len(want), sqlMismatches)
}

func TestSessionMessageCRUD(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	s, err := db.CreateSession(Session{Source: "cli", Title: "hello", Model: "mock-model"})
	if err != nil {
		t.Fatal(err)
	}
	if s.ID == "" {
		t.Fatal("expected id")
	}
	got, ok, err := db.GetSession(s.ID)
	if err != nil || !ok {
		t.Fatalf("get: ok=%v err=%v", ok, err)
	}
	if got.Title != "hello" || got.Source != "cli" || got.Model != "mock-model" {
		t.Errorf("roundtrip %+v", got)
	}
	m, err := db.AppendMessage(Message{SessionID: s.ID, Role: "user", Content: "hi there"})
	if err != nil {
		t.Fatal(err)
	}
	if m.ID == 0 {
		t.Fatal("expected message id")
	}
	msgs, err := db.ListMessages(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Content != "hi there" || msgs[0].Role != "user" {
		t.Errorf("messages %+v", msgs)
	}
	got, _, _ = db.GetSession(s.ID)
	if got.MessageCount != 1 {
		t.Errorf("message_count=%d", got.MessageCount)
	}
	list, err := db.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != s.ID {
		t.Errorf("list %+v", list)
	}

	// FTS content index: a user message should be searchable.
	var hits int
	err = db.SQL.QueryRow(`SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH 'hi'`).Scan(&hits)
	if err != nil {
		t.Fatalf("fts query: %v", err)
	}
	if hits < 1 {
		t.Errorf("expected fts hit, got %d", hits)
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateSession(Session{Source: "local", Title: "keep-me"}); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := db.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Title != "keep-me" {
		t.Errorf("reopen lost rows: %+v", list)
	}
}
