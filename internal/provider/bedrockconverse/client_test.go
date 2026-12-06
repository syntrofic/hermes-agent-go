package bedrockconverse_test

import (
	"context"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/provider/bedrockconverse"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

type stubCompleter struct {
	gotModel string
}

func (s *stubCompleter) Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	s.gotModel = req.Model
	return chatcompletions.Result{Content: "ok"}, nil
}

func TestCompleteRequiresBaseURL(t *testing.T) {
	c := &bedrockconverse.Client{}
	_, err := c.Complete(context.Background(), chatcompletions.Request{Model: "m"})
	if err == nil || !strings.Contains(err.Error(), "not ported") {
		t.Fatalf("err=%v", err)
	}
}

func TestCompleteMantlePath(t *testing.T) {
	stub := &stubCompleter{}
	c := &bedrockconverse.Client{BaseURL: "https://example.test/bedrock", Inner: stub}
	out, err := c.Complete(context.Background(), chatcompletions.Request{Model: "openai.gpt-5.4"})
	if err != nil || out.Content != "ok" || stub.gotModel != "openai.gpt-5.4" {
		t.Fatalf("out=%+v err=%v stub=%+v", out, err, stub)
	}
}
