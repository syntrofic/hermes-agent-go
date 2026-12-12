package bedrockconverse_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/provider/bedrockconverse"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

func TestConverseBearerHappyPath(t *testing.T) {
	srv := httpxtest.New(t)
	path := "/model/amazon.nova-lite-v1:0/converse"
	srv.Handle("POST", path, httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if rec.Header.Get("Authorization") != "Bearer TESTONLY-bedrock" {
			t.Fatalf("auth=%q", rec.Header.Get("Authorization"))
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"output": map[string]any{
				"message": map[string]any{
					"role": "assistant",
					"content": []any{
						map[string]any{"text": "hello from converse"},
					},
				},
			},
		})
	}))
	c := &bedrockconverse.Client{
		APIKey: "TESTONLY-bedrock", Region: "us-east-1", ConverseBase: srv.URL,
	}
	out, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "amazon.nova-lite-v1:0",
		Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil || out.Content != "hello from converse" {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestConverseRequiresToken(t *testing.T) {
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	c := &bedrockconverse.Client{}
	_, err := c.Complete(context.Background(), chatcompletions.Request{Model: "m", Messages: []chatcompletions.Message{{Role: "user", Content: "x"}}})
	if err == nil || !strings.Contains(err.Error(), "AWS_BEARER_TOKEN_BEDROCK") {
		t.Fatalf("%v", err)
	}
}
