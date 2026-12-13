package approvals

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestGatewayQueueReplayResolveAndWithdraw(t *testing.T) {
	profile, session := t.TempDir(), "one"
	t.Cleanup(func() { ReleaseSession(profile, session) })
	entry := Enqueue(profile, session, Request{
		RequestID: "request-1", Command: "sudo id", PatternKey: "sudo",
		PatternKeys: []string{"sudo"}, AllowSession: true, AllowPermanent: true,
	})
	if got := List(profile, session); len(got) != 1 || len(got[0].Choices) != 4 {
		t.Fatalf("pending = %#v", got)
	}
	if !Received(profile, session, "request-1") || Received(profile, "other", "request-1") {
		t.Fatal("receipt crossed a session boundary")
	}
	if n := Resolve(profile, session, "session", "request-1", false, ""); n != 1 {
		t.Fatalf("resolved = %d", n)
	}
	decision, err := entry.Wait(context.Background(), time.Second)
	if err != nil || !decision.Answered || decision.Choice != "session" {
		t.Fatalf("decision = %#v, %v", decision, err)
	}
	if len(List(profile, session)) != 0 || Resolve(profile, session, "deny", "request-1", false, "") != 0 {
		t.Fatal("settled request remained pending")
	}
	entry = Enqueue(profile, session, Request{RequestID: "request-2", Command: "rm build", PatternKey: "rm"})
	if n := Withdraw(profile, session, "request-2"); n != 1 {
		t.Fatalf("withdrawn = %d", n)
	}
	if decision, err := entry.Wait(context.Background(), time.Second); err != nil || decision.Answered || decision.Choice != "" {
		t.Fatalf("withdrawal became an answer: %#v, %v", decision, err)
	}
}

func TestGatewayQueueFIFOAllAndTimeout(t *testing.T) {
	profile, session := t.TempDir(), "one"
	t.Cleanup(func() { ReleaseSession(profile, session) })
	first := Enqueue(profile, session, Request{RequestID: "first", Command: "first", PatternKey: "x"})
	second := Enqueue(profile, session, Request{RequestID: "second", Command: "second", PatternKey: "y"})
	if n := Resolve(profile, session, "allow", "", false, ""); n != 1 {
		t.Fatalf("FIFO resolved = %d", n)
	}
	if got, _ := first.Wait(context.Background(), time.Second); got.Choice != "once" {
		t.Fatalf("alias widened scope: %#v", got)
	}
	if _, err := second.Wait(context.Background(), time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout = %v", err)
	}
	third := Enqueue(profile, session, Request{RequestID: "third", Command: "third", PatternKey: "z"})
	if n := Resolve(profile, session, "deny", "", true, "no"); n != 2 {
		t.Fatalf("all resolved = %d", n)
	}
	if got, _ := third.Wait(context.Background(), time.Second); got.Choice != "deny" || got.Reason != "no" {
		t.Fatalf("all decision = %#v", got)
	}
}
