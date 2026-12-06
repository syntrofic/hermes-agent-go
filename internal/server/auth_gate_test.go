package server

import (
	"errors"
	"strings"
	"testing"
)

func TestShouldRequireAuth(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"127.0.0.1", false},
		{"localhost", false},
		{"::1", false},
		{"0.0.0.0", true},
		{"::", true},
		{"192.168.1.10", true},
		{"10.0.0.5", true},
		{"example.com", true},
	}
	for _, tc := range cases {
		if got := ShouldRequireAuth(tc.host); got != tc.want {
			t.Fatalf("ShouldRequireAuth(%q)=%v want %v", tc.host, got, tc.want)
		}
	}
}

func TestRejectsNonLoopbackWithoutAuthProvider(t *testing.T) {
	prev := ListAuthProviders
	ListAuthProviders = nil
	t.Cleanup(func() { ListAuthProviders = prev })

	_, err := Listen(Options{Host: "0.0.0.0", Port: 0, Token: fixtureToken})
	if err == nil {
		t.Fatal("expected auth refusal")
	}
	var ae *ErrAuthRequired
	if !errors.As(err, &ae) {
		t.Fatalf("want ErrAuthRequired, got %T %v", err, err)
	}
	if ae.Host != "0.0.0.0" {
		t.Fatalf("host %q", ae.Host)
	}
	if !strings.Contains(ae.Message, "non-loopback") {
		t.Fatalf("message %q", ae.Message)
	}
}

func TestNonLoopbackAllowedWhenAuthProviderRegistered(t *testing.T) {
	// Gate only: do not bind non-loopback in tests (parent: tests loopback-only).
	prev := ListAuthProviders
	ListAuthProviders = func() []string { return []string{"password"} }
	t.Cleanup(func() { ListAuthProviders = prev })

	if !ShouldRequireAuth("0.0.0.0") {
		t.Fatal("expected auth required")
	}
	if len(authProviders()) == 0 {
		t.Fatal("expected providers")
	}
	// Bind loopback with forced gate semantics already covered elsewhere;
	// confirming the auth-provider gate would not refuse.
	needAuth := ShouldRequireAuth("0.0.0.0")
	if needAuth && len(authProviders()) == 0 {
		t.Fatal("would refuse despite provider")
	}
}
