package bedrockconverse_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/provider/bedrockconverse"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

func TestConverseSigV4HappyPath(t *testing.T) {
	srv := httpxtest.New(t)
	path := "/model/amazon.nova-lite-v1:0/converse"
	srv.Handle("POST", path, httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		auth := rec.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=TESTONLYAKIA/") {
			t.Fatalf("auth=%q", auth)
		}
		if !strings.Contains(auth, "SignedHeaders=") || !strings.Contains(auth, "Signature=") {
			t.Fatalf("auth=%q", auth)
		}
		if rec.Header.Get("X-Amz-Date") == "" {
			t.Fatal("missing X-Amz-Date")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"output": map[string]any{
				"message": map[string]any{
					"role":    "assistant",
					"content": []any{map[string]any{"text": "sigv4 ok"}},
				},
			},
		})
	}))
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	c := &bedrockconverse.Client{
		Region: "us-east-1", ConverseBase: srv.URL,
		Creds: bedrockconverse.AWSCreds{AccessKey: "TESTONLYAKIA", SecretKey: "TESTONLYSECRET"},
		Now:   time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
	}
	out, err := c.Complete(context.Background(), chatcompletions.Request{
		Model:    "amazon.nova-lite-v1:0",
		Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
	})
	if err != nil || out.Content != "sigv4 ok" {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestSignSigV4Deterministic(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://bedrock-runtime.us-east-1.amazonaws.com/model/m/converse", strings.NewReader(`{"messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	body := []byte(`{"messages":[]}`)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	err := bedrockconverse.SignSigV4(req, body, bedrockconverse.AWSCreds{
		AccessKey: "TESTONLYAKIA", SecretKey: "TESTONLYSECRET",
	}, "us-east-1", "bedrock", now)
	if err != nil {
		t.Fatal(err)
	}
	auth1 := req.Header.Get("Authorization")
	req2, _ := http.NewRequest(http.MethodPost, "https://bedrock-runtime.us-east-1.amazonaws.com/model/m/converse", strings.NewReader(`{"messages":[]}`))
	req2.Header.Set("Content-Type", "application/json")
	_ = bedrockconverse.SignSigV4(req2, body, bedrockconverse.AWSCreds{
		AccessKey: "TESTONLYAKIA", SecretKey: "TESTONLYSECRET",
	}, "us-east-1", "bedrock", now)
	if auth1 != req2.Header.Get("Authorization") {
		t.Fatalf("nondeterministic:\n%s\n%s", auth1, req2.Header.Get("Authorization"))
	}
}
