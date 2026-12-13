package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type resumeCaptureCompleter struct {
	last chatcompletions.Request
}

func (c *resumeCaptureCompleter) Complete(_ context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	c.last = req
	return chatcompletions.Result{Content: "done"}, nil
}

func TestResumedLoopReplaysMultimodalToolResult(t *testing.T) {
	profileHome := t.TempDir()
	db, err := store.Open(filepath.Join(profileHome, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.CreateSession(store.Session{ID: "sid", Source: "local", CreatedSource: "oneshot"}); err != nil {
		t.Fatal(err)
	}
	now := float64(time.Now().UnixNano()) / 1e9
	rows := []store.Message{
		{SessionID: "sid", Role: "user", Content: "capture", Timestamp: now},
		{SessionID: "sid", Role: "assistant", Timestamp: now + 1, ToolCalls: `[{"id":"call_capture","type":"function","function":{"name":"computer_use","arguments":"{}"}}]`},
		{SessionID: "sid", Role: "tool", Content: "capture summary", Timestamp: now + 2, ToolCallID: "call_capture", ToolName: "computer_use"},
	}
	images := []chatcompletions.Image{{MIME: "image/png", Base64: "QQ=="}}
	rows[2].APIContent = chatcompletions.EncodeMultimodalToolResultParts("capture body", rows[2].Content, images)
	for _, row := range rows {
		if _, err = db.AppendMessage(row); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	turn, err := store.Open(filepath.Join(profileHome, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer turn.Close()
	lease, err := turn.BeginResumeTurn("sid")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	client := &resumeCaptureCompleter{}
	req := chatcompletions.NewOneshotRequest("mock-model", "SYS", "continue", "medium", nil)
	_, err = runResumedLoop(context.Background(), LoopOpts{Client: client, Request: req, ValidNames: []string{}}, "sid", time.Now(), "", lease, profileHome)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, msg := range client.last.Messages {
		if msg.Role != "tool" || msg.ToolCallID != "call_capture" {
			continue
		}
		found = true
		if msg.Content != "capture body" || msg.ToolSummary != "capture summary" || len(msg.Images) != 1 || msg.Images[0].Base64 != "QQ==" {
			t.Fatalf("tool message %#v", msg)
		}
		raw, err := json.Marshal(msg)
		if err != nil || !strings.Contains(string(raw), `"type":"image_url"`) {
			t.Fatalf("wire %s %v", raw, err)
		}
	}
	if !found {
		t.Fatal("missing stored tool result")
	}
}
