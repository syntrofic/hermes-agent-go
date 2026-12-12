package tuigateway

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestRollbackRewindsOnlyNewestTurn(t *testing.T) {
	history := []any{
		map[string]any{"role": "user", "timestamp": 10.0},
		map[string]any{"role": "assistant", "timestamp": 11.0},
		map[string]any{"role": "user", "timestamp": 12.0},
		map[string]any{"role": "assistant", "timestamp": 12.2},
	}
	if rollbackRewindsNewestTurn(history, 12.5, true) {
		t.Fatal("a turn that ended before the checkpoint must stay")
	}
	if !rollbackRewindsNewestTurn(history, 11.5, true) {
		t.Fatal("the turn that made the checkpoint must be rewound")
	}
	if !rollbackRewindsNewestTurn(history, 0, false) {
		t.Fatal("unknown times retain the legacy rewind behavior")
	}
}

func TestRollbackRPCsListDiffRestoreAndRewind(t *testing.T) {
	s := attachmentTestSession(t)
	if err := os.WriteFile(filepath.Join(s.CWD, "go.mod"), []byte("module rollback.test\n\ngo 1.27\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s.SessionKey = "rollback-session"
	s.options = map[string]any{"checkpoints": true}
	t.Setenv("HERMES_CHECKPOINTS_DISABLE", "")
	file := filepath.Join(s.CWD, "rollback.txt")
	if err := os.WriteFile(file, []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m := checkpoints.New(s.ProfileHome, s.CWD, true)
	if _, err := m.Capture("baseline"); err != nil {
		t.Fatal(err)
	}
	baseline := m.List()[0]
	if err := os.WriteFile(file, []byte("after\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.RecordResult(file, checkpoints.FileDigest(file))
	db, err := store.Open(store.DefaultPath(s.ProfileHome))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.CreateSession(store.Session{ID: s.SessionKey, Source: "cli"}); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"before checkpoint", "after checkpoint"} {
		role := []string{"user", "assistant"}[i]
		if _, err = db.AppendMessage(store.Message{SessionID: s.SessionKey, Role: role, Content: text, Timestamp: baseline.TakenAt + float64(i+1)}); err != nil {
			t.Fatal(err)
		}
	}
	s.History, err = displayHistory(db, s.SessionKey)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method string, params ownerParams) ownerParams {
		t.Helper()
		params["session_id"] = s.RuntimeID
		return ownerRPC(t, Conn{}, method, params, "")
	}
	listed := call("rollback.list", ownerParams{})
	if listed["enabled"] != true || len(listed["checkpoints"].([]any)) != 1 {
		t.Fatal(listed)
	}
	diff := call("rollback.diff", ownerParams{"hash": "1"})
	if diff["stat"] == "" {
		t.Fatal(diff)
	}
	restored := call("rollback.restore", ownerParams{"hash": "1", "file_path": "rollback.txt"})
	if restored["success"] != true {
		t.Fatal(restored)
	}
	if body, err := os.ReadFile(file); err != nil || string(body) != "before\n" {
		t.Fatal(string(body), err)
	}
	if rows, err := db.ListMessages(s.SessionKey); err != nil || len(rows) != 2 {
		t.Fatal("file-scoped restore changed history", len(rows), err)
	}
	if err := os.WriteFile(file, []byte("again\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.RecordResult(file, checkpoints.FileDigest(file))
	restored = call("rollback.restore", ownerParams{"hash": baseline.Hash})
	if restored["success"] != true || restored["history_removed"] != 2 {
		t.Fatal(restored)
	}
	if rows, err := db.ListMessages(s.SessionKey); err != nil || len(rows) != 0 {
		t.Fatal("whole-tree restore did not rewind the newest turn", len(rows), err)
	}
}

func TestRollbackRPCRejectsBusyWholeTreeRestore(t *testing.T) {
	s := attachmentTestSession(t)
	s.SessionKey = "busy-rollback"
	s.Running = true
	ownerRPC(t, Conn{}, "rollback.restore", ownerParams{"session_id": s.RuntimeID, "hash": "1"}, "session busy")
	resp := rollbackRestore(Conn{}, 1, ownerParams{"session_id": s.RuntimeID, "hash": "1", "all": "yes"}).(rpcResponse)
	if resp.Error == nil || resp.Error.Code != 4001 {
		t.Fatal(resp)
	}
}
