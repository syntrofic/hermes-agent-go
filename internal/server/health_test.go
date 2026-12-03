package server

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

func TestHealthEndpointOnLoopback(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: Handler(), ReadHeaderTimeout: 2 * time.Second}
	done := make(chan struct{})
	go func() {
		_ = srv.Serve(ln)
		close(done)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		<-done
	})

	addr := ln.Addr().String()
	if host, _, _ := net.SplitHostPort(addr); host != "127.0.0.1" {
		t.Fatalf("bound %q, want 127.0.0.1", addr)
	}

	resp, err := http.Get("http://" + addr + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d body %s", resp.StatusCode, body)
	}
	var got Health
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.Version != version.Version || got.DisplayVersion != version.Version {
		t.Fatalf("health %+v", got)
	}
	if got.Commit != version.Commit && !(version.Commit == "" && got.Commit == "dev") {
		t.Fatalf("commit %q version.Commit=%q", got.Commit, version.Commit)
	}
	if got.AuthRequired {
		t.Fatalf("auth_required should be false until dashboard auth is implemented: %+v", got)
	}
	// Official typography uses snake_case auth_required next to camelCase displayVersion.
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["auth_required"]; !ok {
		t.Fatalf("missing auth_required: %s", body)
	}
	if _, ok := raw["displayVersion"]; !ok {
		t.Fatalf("missing displayVersion: %s", body)
	}
}
