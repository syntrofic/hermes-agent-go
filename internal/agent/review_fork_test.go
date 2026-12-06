package agent_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/auxclient"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestRunSkillsReviewFinalOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"review done\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	main := provider.Runtime{
		Provider: "custom", APIMode: provider.APIModeChat,
		BaseURL: srv.URL, APIKey: "TESTONLY-review-key", Model: "mock-review",
	}
	client := &chatcompletions.Client{BaseURL: srv.URL, APIKey: "TESTONLY-review-key"}
	meta := agent.RunSkillsReview(context.Background(), agent.SkillsReviewOpts{
		Prompt: "consolidate skills",
		Resolve: auxclient.ResolveOpts{
			Main:      &main,
			TaskBlock: &auxclient.TaskBlock{Provider: "auto", Model: "mock-review", TimeoutSec: 5},
		},
		Client:   client,
		MaxTurns: 2,
	})
	if pyval.Str(mustGet(t, meta, "final")) != "review done" {
		t.Fatalf("final=%v", meta.M["final"])
	}
	if meta.M["error"] != nil {
		t.Fatalf("error=%v", meta.M["error"])
	}
	if pyval.Str(mustGet(t, meta, "model")) != "mock-review" {
		t.Fatalf("model=%v", meta.M["model"])
	}
}

func TestRunSkillsReviewEmptyPrompt(t *testing.T) {
	meta := agent.RunSkillsReview(context.Background(), agent.SkillsReviewOpts{})
	if pyval.Str(mustGet(t, meta, "error")) != "empty prompt" {
		t.Fatalf("%v", meta.M["error"])
	}
}

func mustGet(t *testing.T, m *pyval.Map, k string) any {
	t.Helper()
	v, ok := m.Get(k)
	if !ok {
		t.Fatalf("missing %s", k)
	}
	return v
}
