package tuigateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestKanbanOwnerSubprocess(t *testing.T) {
	if os.Getenv("HERMES_KANBAN_TASK") == "" || os.Getenv("HERMES_SESSION_SOURCE") != "kanban" {
		return
	}
	os.Exit(ExecuteKanbanTurn(context.Background(), os.Stdin, os.Stdout))
}
func TestAuthorityKanbanAttempt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("HERMES_KANBAN_HOME", dir)
	for _, key := range []string{"HERMES_KANBAN_TASK", "HERMES_KANBAN_BOARD", "HERMES_KANBAN_DB", "HERMES_KANBAN_WORKSPACES_ROOT", "HERMES_KANBAN_ATTACHMENTS_ROOT", "HERMES_KANBAN_CLAIM_LOCK", "HERMES_DELEGATED_CHILD_CONTEXT", "OPENROUTER_API_KEY"} {
		t.Setenv(key, "")
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model    string
			Messages []struct{ Content string }
			Tools    []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != "test-worker" || len(request.Messages) < 2 || !strings.Contains(request.Messages[1].Content, "owner-test") {
			t.Errorf("bad model request: %s %v", request.Model, err)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if requests.Add(1) == 1 {
			enabled := false
			for _, tool := range request.Tools {
				switch tool.Function.Name {
				case "kanban_list", "kanban_unblock":
					t.Errorf("worker must not grant %s", tool.Function.Name)
				case "kanban_complete":
					enabled = true
				}
			}
			if !enabled {
				t.Error("missing worker handoff tools")
			}
			fn := ownerParams{"name": "kanban_complete", "arguments": `{"summary":"work finished"}`}
			call := ownerParams{"index": 0, "id": "kb1", "type": "function", "function": fn}
			payload, _ := json.Marshal(ownerParams{"choices": []any{ownerParams{"delta": ownerParams{"tool_calls": []any{call}}, "finish_reason": "tool_calls"}}})
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", payload)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"model output\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	t.Setenv("OPENAI_API_KEY", "mock-localonly")
	t.Setenv("CUSTOM_BASE_URL", srv.URL)
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	cfg := fmt.Sprintf("model:\n  provider: custom\n  default: test-worker\n  api_key: mock-localonly\n  base_url: %s\n", srv.URL)
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	db, path, err := kanban.OpenRW("default")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	profile := "default"
	task, err := kanban.CreateTask(db, kanban.CreateOpts{Title: "owner-test", Assignee: &profile})
	if err != nil {
		t.Fatal(err)
	}
	lock := kanban.HostPrefix() + "fixture"
	if _, ok, err := kanban.ClaimTask(db, task, 600, lock); !ok || err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	if err := kanban.SetWorkspacePath(db, task, workspace); err != nil {
		t.Fatal(err)
	}
	run := kanban.TaskRunID(db, task)
	if run == nil {
		t.Fatal("no run")
	}
	start := func(instance string) Conn {
		a, err := NewAuthority(context.Background(), dir, instance)
		if err != nil {
			t.Fatal(err)
		}
		a.kanbanWorkerArgv = []string{"-test.run=^TestKanbanOwnerSubprocess$"}
		return Conn{Authority: a, LocalOperator: true}
	}
	c := start("one")
	defer func() { c.Authority.Close() }()
	p := ownerParams{"run_id": *run, "board": "default", "task_id": task, "db": path, "claim_lock": lock}
	other := c
	other.LocalOperator = false
	ownerRPC(t, other, "kanban.run", p, "permission_denied")
	other = c
	other.OwnerCapabilities = map[string]bool{"session:read": true}
	ownerRPC(t, other, "kanban.run", p, "permission_denied")
	p["claim_lock"] = "wrong"
	ownerRPC(t, c, "kanban.run", p, "stale_kanban_claim")
	p["claim_lock"] = lock
	p["db"] = filepath.Join(dir, "config.yaml")
	ownerRPC(t, c, "kanban.run", p, "invalid_kanban_claim")
	p["db"] = path
	first := ownerRPC(t, c, "kanban.run", p, "")
	sid := first["session_id"].(string)
	receiptID := first["receipt"].(ownerParams)["admission_id"]
	retry := func() {
		got := ownerRPC(t, c, "kanban.run", p, "")
		if got["session_id"] != sid || got["receipt"].(ownerParams)["admission_id"] != receiptID {
			t.Fatal("duplicate admission")
		}
	}
	retry()
	end := time.Now().Add(15 * time.Second)
	for {
		receipt := ownerRPC(t, c, "prompt.receipt", ownerParams{"session_id": sid, "admission_id": receiptID}, "")
		if receipt["status"] == "terminal" {
			if receipt["outcome"] != "completed" {
				t.Fatalf("receipt=%v calls=%d", receipt, requests.Load())
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("timeout")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if requests.Load() != 2 || os.Getenv("HERMES_KANBAN_TASK") != "" {
		t.Fatal("duplicate execution or environment leaked")
	}
	if record, ok := kanban.GetTask(db, task); !ok || record.Status != "done" {
		t.Fatal("worker did not finish the card")
	}
	retry()
	claim := kanban.WorkerClaim{TaskID: task, RunID: *run, ClaimLock: lock}
	if result, err := claim.Result(db); err != nil || result.Output != "model output" || result.Exit != 0 {
		t.Fatal(result, err)
	}
	c.Authority.Close()
	c = start("two")
	retry()
	p["claim_lock"] = "forged"
	ownerRPC(t, c, "kanban.run", p, "permission_denied")
	state, err := store.OpenReadOnly(store.DefaultPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	var total int
	if err = state.SQL.QueryRow("SELECT count(*) FROM sessions WHERE id=? AND source='kanban'", sid).Scan(&total); err != nil || total != 1 {
		t.Fatal(total, err)
	}
	if requests.Load() != 2 {
		t.Fatal("retry ran model")
	}
}
