package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func TestDashboardGatewayMatchOfficial(t *testing.T) {
	dir := p10bHome(t)
	b, err := os.ReadFile("testdata/dashboard_gateway.json")
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Actions []struct {
			Target   string
			Args     []string
			Response map[string]any
		}
		Drains []struct {
			Body     json.RawMessage
			Status   int
			Response map[string]any
		}
		Plan map[string]any
	}
	if err := json.Unmarshal(b, &suite); err != nil {
		t.Fatal(err)
	}
	if len(suite.Actions) != 5 || len(suite.Drains) != 5 {
		t.Fatal("incomplete fixture")
	}
	fake := filepath.Join(dir, "fake-gateway")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var invoked []string
	var children []*proc.Process
	s := &Server{token: fixtureToken}
	s.gatewayActions.plan = func() map[string]any { return suite.Plan }
	s.gatewayActions.start = func(name string, args []string) (*proc.Process, error) {
		invoked = slices.Clone(args)
		p, err := proc.StartWithOutput(context.Background(), proc.Cmd{Argv: append([]string{fake}, args...), Env: []string{"HOME=" + dir}, Setsid: true}, io.Discard, io.Discard)
		if err == nil {
			children = append(children, p)
		}
		return p, err
	}
	h := s.Handler()
	base := "/api/gateway/"
	for _, tc := range suite.Actions {
		invoked = nil
		resp := dashboardSettingsCall(h, "POST", base+tc.Target, fixtureToken, "")
		var got map[string]any
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &got) != nil || !slices.Equal(invoked, tc.Args) {
			t.Fatalf("%s: code %d, args %v", tc.Target, resp.Code, invoked)
		}
		if pid, ok := got["pid"].(float64); !ok || int(pid) != children[len(children)-1].Pid {
			t.Fatal("child PID")
		}
		got["pid"] = float64(1947)
		if !reflect.DeepEqual(got, tc.Response) {
			t.Fatalf("%s response differs", tc.Target)
		}
	}
	for _, p := range children {
		if code, err := p.Wait(); err != nil || code != 0 {
			t.Fatal("fake child failed")
		}
	}
	resp := dashboardSettingsCall(h, "GET", base+"migrate/plan", fixtureToken, "")
	var plan map[string]any
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &plan) != nil || !reflect.DeepEqual(plan, suite.Plan) {
		t.Fatal("plan response")
	}
	path := filepath.Join(dir, ".drain_request.json")
	for _, tc := range suite.Drains {
		resp := dashboardSettingsCall(h, "POST", base+"drain", fixtureToken, string(tc.Body))
		var got map[string]any
		if resp.Code != tc.Status || json.Unmarshal(resp.Body.Bytes(), &got) != nil {
			t.Fatalf("drain: code %d", resp.Code)
		}
		if got["action"] == "drain" {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var marker map[string]any
			if json.Unmarshal(b, &marker) != nil || marker["action"] != "drain" || marker["principal"] != "dashboard" || marker["requested_at"] != got["requested_at"] || marker["suppress_notification"] != got["suppress_notification"] {
				t.Fatal("drain marker")
			}
			if _, err := time.Parse(time.RFC3339Nano, marker["requested_at"].(string)); err != nil {
				t.Fatal("request time")
			}
			delete(got, "requested_at")
		}
		if !reflect.DeepEqual(got, tc.Response) {
			t.Fatal("drain response differs")
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("cancel left marker behind")
	}
}

func TestDashboardGatewayGuards(t *testing.T) {
	dir := p10bHome(t)
	named := seedFixtureProfile(t, "worker")
	dashboardSeed(t, filepath.Join(named, "config.yaml"), "{}\n")
	calls := 0
	s := &Server{token: fixtureToken}
	s.gatewayActions.start = func(name string, args []string) (*proc.Process, error) {
		calls++
		return nil, errors.New("TESTONLY-private-diagnostic")
	}
	h := s.Handler()
	for _, path := range []string{"start", "stop", "restart", "migrate", "drain", "migrate/plan"} {
		method := "POST"
		if path == "migrate/plan" {
			method = "GET"
		}
		if resp := dashboardSettingsCall(h, method, "/api/gateway/"+path, "", ""); resp.Code != 401 {
			t.Fatalf("unauthorized %s", path)
		}
	}
	for _, tc := range []struct {
		target string
		status int
	}{
		{"start?profile=../foreign", 400}, {"start?profile=missing", 404},
		{"start?profile=worker", 409}, {"stop?interrupt=wrong", 422},
	} {
		resp := dashboardSettingsCall(h, "POST", "/api/gateway/"+tc.target, fixtureToken, "")
		if resp.Code != tc.status {
			t.Fatalf("%s: %d", tc.target, resp.Code)
		}
	}
	if calls != 0 {
		t.Fatal("started child before validation")
	}
	resp := dashboardSettingsCall(h, "POST", "/api/gateway/restart", fixtureToken, "")
	if resp.Code != 500 || calls != 1 || strings.Contains(resp.Body.String(), "TESTONLY-private") {
		t.Fatal("unexpected spawn failure")
	}
	// Keep the socket name short enough for sockaddr_un on macOS.
	tmp, err := os.MkdirTemp("", "gw-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmp) })
	path := filepath.Join(tmp, "control")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	dashboardSeed(t, filepath.Join(dir, "gateway.sock.path"), path)
	done := make(chan bool, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			done <- false
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil || !strings.Contains(line, "active-work") {
			done <- false
			return
		}
		_, err = io.WriteString(c, `{"ok":true,"result":{"active_agents":2,"active_work":[]}}`+"\n")
		done <- err == nil
	}()
	resp = dashboardSettingsCall(h, "POST", "/api/gateway/stop", fixtureToken, "")
	if resp.Code != 409 || !strings.Contains(resp.Body.String(), "interrupt=true") || calls != 1 {
		t.Fatal("unguarded live work")
	}
	if !<-done {
		t.Fatal("missing gateway control query")
	}
	resp = dashboardSettingsCall(h, "POST", "/api/gateway/stop?interrupt=true", fixtureToken, "")
	if resp.Code != 500 || calls != 2 {
		t.Fatal("explicit interruption not forwarded")
	}
}
