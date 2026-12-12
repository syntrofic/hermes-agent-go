package auxclient_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/auxclient"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

func TestTaskFromConfigDefaults(t *testing.T) {
	block := auxclient.TaskFromConfig(config.Defaults(), "profile_describer")
	if block.Provider != "auto" {
		t.Fatalf("provider=%q", block.Provider)
	}
	if block.TimeoutSec != 60 {
		t.Fatalf("timeout=%v", block.TimeoutSec)
	}
	cur := auxclient.TaskFromConfig(config.Defaults(), "curator")
	if cur.TimeoutSec != 600 {
		t.Fatalf("curator timeout=%v", cur.TimeoutSec)
	}
}

func TestResolveAutoInheritsMain(t *testing.T) {
	main := provider.Runtime{
		Provider: "openrouter", Requested: "openrouter",
		APIMode: provider.APIModeChat, BaseURL: "http://127.0.0.1:9",
		APIKey: "TESTONLY-main-key", Model: "main-model",
	}
	block := auxclient.TaskBlock{Provider: "auto", Model: "aux-model", TimeoutSec: 12}
	got, err := auxclient.Resolve(auxclient.ResolveOpts{
		Task: "compression", Main: &main, TaskBlock: &block,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Runtime.Model != "aux-model" {
		t.Fatalf("model=%q", got.Runtime.Model)
	}
	if got.Runtime.APIKey != "TESTONLY-main-key" || got.Runtime.BaseURL != main.BaseURL {
		t.Fatalf("did not inherit main creds: %+v", got.Runtime)
	}
	if got.Runtime.APIMode != provider.APIModeChat {
		t.Fatalf("api_mode=%q", got.Runtime.APIMode)
	}
}

func TestResolveExplicitProvider(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "TESTONLY-deepseek-key")
	t.Setenv("HERMES_INFERENCE_MODEL", "deepseek-chat")
	block := auxclient.TaskBlock{Provider: "deepseek", Model: "deepseek-chat"}
	got, err := auxclient.Resolve(auxclient.ResolveOpts{Task: "approval", TaskBlock: &block})
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "deepseek" || got.Runtime.APIMode != provider.APIModeChat {
		t.Fatalf("got %+v", got)
	}
	if got.Runtime.APIKey != "TESTONLY-deepseek-key" {
		t.Fatalf("key not resolved")
	}
}

func TestCallMockChatCompletions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req chatcompletions.Request
		_ = json.Unmarshal(body, &req)
		if req.Model != "mock-aux" || len(req.Messages) < 1 {
			t.Errorf("bad request %+v", req)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"AUX_OK\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	main := provider.Runtime{
		Provider: "custom", APIMode: provider.APIModeChat,
		BaseURL: srv.URL, APIKey: "TESTONLY-aux-key", Model: "mock-aux",
	}
	client := &chatcompletions.Client{BaseURL: srv.URL, APIKey: "TESTONLY-aux-key"}
	got, err := auxclient.Call(context.Background(), auxclient.CallOpts{
		ResolveOpts: auxclient.ResolveOpts{
			Task:      "profile_describer",
			Main:      &main,
			TaskBlock: &auxclient.TaskBlock{Provider: "auto", Model: "mock-aux", TimeoutSec: 5},
		},
		User:   "describe this profile in one sentence",
		Client: client,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "AUX_OK" {
		t.Fatalf("content=%q", got.Content)
	}
	if got.Model != "mock-aux" {
		t.Fatalf("model=%q", got.Model)
	}
}

func TestDialAPIModes(t *testing.T) {
	cases := []provider.Runtime{
		{APIMode: provider.APIModeChat, BaseURL: "http://127.0.0.1:1"},
		{APIMode: provider.APIModeAnthropic, BaseURL: "http://127.0.0.1:1"},
		{APIMode: provider.APIModeResponses, BaseURL: "http://127.0.0.1:1"},
		{APIMode: provider.APIModeChat, Native: "gemini", BaseURL: "http://127.0.0.1:1"},
	}
	for _, rt := range cases {
		if auxclient.Dial(rt) == nil {
			t.Fatalf("Dial nil for %+v", rt)
		}
	}
	if auxclient.Dial(provider.Runtime{APIMode: "bedrock"}) != nil {
		t.Fatal("short name bedrock should not dial")
	}
	if auxclient.Dial(provider.Runtime{APIMode: provider.APIModeBedrock}) == nil {
		t.Fatal("bedrock_converse should dial")
	}
}
