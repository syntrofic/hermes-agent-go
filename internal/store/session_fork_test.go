package store

import (
	"errors"
	"testing"
)

func TestBranchConversation(t *testing.T) {
	db, err := Open(DefaultPath(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.CreateSession(Session{ID: "p", Title: "Main", Source: "cli", Model: "model"}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []Message{
		{Role: "user", Content: "first"},
		{Role: "assistant", Content: "", ToolCalls: `[{"id":"t","type":"function","function":{"name":"read_file","arguments":"{}"}}]`},
		{Role: "tool", ToolName: "read_file", ToolCallID: "t", Content: "fixture"},
		{Role: "assistant", Content: "initial reply"},
		{Role: "user", Content: "second"},
		{Role: "assistant", Content: "second reply"},
	} {
		m.SessionID = "p"
		if _, err = db.AppendMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.SQL.Exec(`UPDATE messages SET reasoning_content='note',api_content='sidecar' WHERE session_id='p' AND role='assistant'`); err != nil {
		t.Fatal(err)
	}
	points, err := db.EditPoints("p")
	if err != nil || len(points) != 2 {
		t.Fatal(points, err)
	}
	for _, tc := range []struct {
		id   string
		stop *EditPoint
		size int
	}{{"a", nil, 6}, {"b", &points[1], 4}, {"c", &points[0], 0}} {
		child, err := db.BranchConversation("p", tc.id, "", tc.stop)
		if err != nil || child.ParentID != "p" || child.Title == "" || child.MessageCount != tc.size {
			t.Fatal(child, err)
		}
		rows, e := db.ListMessages(tc.id)
		if e != nil || len(rows) != tc.size {
			t.Fatal(rows, e)
		}
		if tc.size == 0 {
			continue
		}
		if rows[1].ToolCalls == "" || rows[2].ToolCallID != "t" {
			t.Error("lost tool call")
		}
		var n int
		if err = db.SQL.QueryRow(`SELECT count(*) FROM messages WHERE session_id=? AND api_content='sidecar' AND reasoning_content='note'`, tc.id).Scan(&n); err != nil || n == 0 {
			t.Fatal(n, err)
		}
	}
	if _, err = db.AppendMessage(Message{SessionID: "p", Role: "user", Content: "new turn"}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.BranchConversation("p", "d", "", &points[1]); !errors.Is(err, ErrEditChanged) {
		t.Fatal(err)
	}
	turn, err := db.BeginResumeTurn("p")
	if err != nil {
		t.Fatal(err)
	}
	defer turn.Release()
	if _, err = db.BranchConversation("p", "e", "", nil); err == nil || err.Error() != "session busy" {
		t.Fatal(err)
	}
	if _, err = turn.Rewind(RewindTarget{Selected: &points[1], RowID: points[1].Row, AllowDeep: true}); !errors.Is(err, ErrEditChanged) {
		t.Fatal(err)
	}
	if rows, e := db.ListMessages("p"); e != nil || len(rows) != 7 {
		t.Fatal(len(rows), e)
	}
}
