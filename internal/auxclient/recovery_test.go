package auxclient_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/auxclient"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

type seqClient struct {
	n    int
	fail int
}

func (s *seqClient) Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	s.n++
	if s.n <= s.fail {
		return chatcompletions.Result{}, errors.New("TESTONLY-primary-fail")
	}
	return chatcompletions.Result{Content: "recovered"}, nil
}

func TestCallWithRecoveryFallsBack(t *testing.T) {
	cli := &seqClient{fail: 1}
	block := &auxclient.TaskBlock{
		Provider: "custom",
		Model:    "primary",
		BaseURL:  "http://127.0.0.1:9/v1",
		APIKey:   "TESTONLY",
		APIMode:  provider.APIModeChat,
		FallbackChain: []auxclient.FallbackEntry{{
			Provider: "custom", Model: "fallback", BaseURL: "http://127.0.0.1:9/v1", APIKey: "TESTONLY", APIMode: provider.APIModeChat,
		}},
	}
	out, err := auxclient.CallWithRecovery(context.Background(), auxclient.CallOpts{
		ResolveOpts: auxclient.ResolveOpts{
			TaskBlock: block,
			Main:      &provider.Runtime{Provider: "custom", APIMode: provider.APIModeChat, BaseURL: "http://127.0.0.1:9/v1", APIKey: "k", Model: "m"},
		},
		User:   "hi",
		Client: cli,
	})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if out.Content != "recovered" || cli.n != 2 {
		t.Fatalf("out=%+v n=%d", out, cli.n)
	}
}

func TestCallWithRecoveryNoChainReturnsPrimaryError(t *testing.T) {
	cli := &seqClient{fail: 99}
	_, err := auxclient.CallWithRecovery(context.Background(), auxclient.CallOpts{
		ResolveOpts: auxclient.ResolveOpts{
			TaskBlock: &auxclient.TaskBlock{Provider: "custom", Model: "m", BaseURL: "http://127.0.0.1:9", APIKey: "k", APIMode: provider.APIModeChat},
			Main:      &provider.Runtime{Provider: "custom", APIMode: provider.APIModeChat, BaseURL: "http://127.0.0.1:9", APIKey: "k", Model: "m"},
		},
		User:   "hi",
		Client: cli,
	})
	if err == nil || !strings.Contains(err.Error(), "TESTONLY-primary-fail") {
		t.Fatalf("err=%v", err)
	}
}

func TestDialBedrockConverse(t *testing.T) {
	if auxclient.Dial(provider.Runtime{APIMode: provider.APIModeBedrock}) == nil {
		t.Fatal("expected bedrock dial")
	}
}
