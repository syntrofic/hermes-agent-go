package auxclient_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/auxclient"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
)

type rejectThenOK struct {
	n int
}

func (r *rejectThenOK) Complete(ctx context.Context, req chatcompletions.Request) (chatcompletions.Result, error) {
	r.n++
	if r.n == 1 && req.Temperature != nil {
		return chatcompletions.Result{}, errors.New(`400 unsupported_parameter: temperature`)
	}
	if r.n == 2 && req.MaxTokens != nil {
		return chatcompletions.Result{}, errors.New(`400 max_tokens is not supported`)
	}
	return chatcompletions.Result{Content: "ok"}, nil
}

func TestCompleteWithParameterRungs(t *testing.T) {
	cli := &rejectThenOK{}
	temp := 0.7
	max := 128
	req := chatcompletions.Request{
		Model: "m", Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
		Temperature: &temp, MaxTokens: &max,
	}
	out, err := auxclient.CompleteWithParameterRungs(context.Background(), cli, req, nil)
	if err != nil || out.Content != "ok" {
		t.Fatalf("%+v %v n=%d", out, err, cli.n)
	}
	if cli.n != 3 {
		t.Fatalf("want 3 attempts, got %d", cli.n)
	}
}

func TestCompleteWithParameterRungsNoMatch(t *testing.T) {
	cli := &rejectThenOK{}
	_, err := auxclient.CompleteWithParameterRungs(context.Background(), cli, chatcompletions.Request{
		Model: "m", Messages: []chatcompletions.Message{{Role: "user", Content: "hi"}},
	}, []auxclient.ParameterRung{{
		Name:    "temperature",
		Matches: func(err error) bool { return strings.Contains(err.Error(), "temperature") },
		Strip: func(req *chatcompletions.Request) bool {
			if req.Temperature == nil {
				return false
			}
			req.Temperature = nil
			return true
		},
	}})
	// first call succeeds because no temperature to reject
	if err != nil {
		t.Fatal(err)
	}
}
