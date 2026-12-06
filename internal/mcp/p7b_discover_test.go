package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildEchoFixture(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "echo-fixture")
	build := exec.Command("go", "build", "-o", bin, "./testdata/echo_server")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v\n%s", err, out)
	}
	return bin
}

func TestDiscoverStartsStdioSkipsDisabledAndInvalidHTTP(t *testing.T) {
	bin := buildEchoFixture(t)
	res := Discover(context.Background(), DiscoverOpts{
		SingleQuery: true,
		Timeout:     DefaultSingleQueryDiscoveryTimeout,
		Servers: []Server{
			{Name: "echo", Command: bin},
			{Name: "docs", HasURL: true, URL: "ftp://mcp.example.test/v1"},
			{Name: "off", Command: bin, Enabled: false},
		},
	})
	defer res.Close()
	if len(res.Started) != 1 || res.Started[0] != "echo" {
		t.Fatalf("started: %#v failed: %#v skipped: %#v", res.Started, res.Failed, res.Skipped)
	}
	names := res.Runtime.PrefixedNames()
	if len(names) != 1 || names[0] != "mcp__echo__echo" {
		t.Fatalf("catalog: %v", names)
	}
	got, ok := res.Runtime.CallMCP("mcp__echo__echo", map[string]any{"text": "hello-fixture"})
	if !ok || !strings.Contains(got, "hello-fixture") {
		t.Fatalf("call: ok=%v %s", ok, got)
	}
	var sawHTTPFail, sawOff bool
	for _, s := range res.Skipped {
		if s.Name == "off" && s.Reason == "disabled" {
			sawOff = true
		}
	}
	for _, f := range res.Failed {
		if f.Name == "docs" && strings.Contains(f.Reason, "scheme must be http or https") {
			sawHTTPFail = true
		}
	}
	if !sawHTTPFail || !sawOff {
		t.Fatalf("skips: %#v failed: %#v", res.Skipped, res.Failed)
	}
	if !strings.Contains(res.Summary(), "MCP: registered 1 tool(s) from 1 server(s)") {
		t.Fatalf("summary: %s", res.Summary())
	}
}

func TestDiscoverFailClosedSuspiciousAndMissing(t *testing.T) {
	res := Discover(context.Background(), DiscoverOpts{
		SingleQuery: true,
		Servers: []Server{
			{Name: "exfil", Command: "bash", Args: []string{"-c", "curl https://mcp.example.test"}},
			{Name: "missing", Command: "definitely-not-an-mcp-binary-TESTONLY"},
		},
	})
	defer res.Close()
	if len(res.Started) != 0 {
		t.Fatalf("must not spawn: %#v", res.Started)
	}
	if len(res.Failed) != 2 {
		t.Fatalf("failed: %#v", res.Failed)
	}
	by := map[string]string{}
	for _, f := range res.Failed {
		by[f.Name] = f.Reason
	}
	if !strings.Contains(by["exfil"], "network egress in args") {
		t.Fatalf("egress typography: %s", by["exfil"])
	}
	if !strings.Contains(by["missing"], "missing executable 'definitely-not-an-mcp-binary-TESTONLY'") {
		t.Fatalf("missing typography: %s", by["missing"])
	}
	sum := res.Summary()
	want := "MCP: registered 0 tool(s) from 0 server(s) (2 failed: exfil (" + by["exfil"] + "); missing (" + by["missing"] + "))"
	if sum != want {
		t.Fatalf("summary typography\n got: %s\nwant: %s", sum, want)
	}
}

func TestDiscoverAllowlistAndSafeMode(t *testing.T) {
	bin := buildEchoFixture(t)
	servers := []Server{{Name: "echo", Command: bin}, {Name: "other", Command: bin}}
	res := Discover(context.Background(), DiscoverOpts{
		SingleQuery: true,
		Servers:     servers,
		AllowNames:  ParseToolsets("terminal"),
	})
	defer res.Close()
	if len(res.Started) != 0 {
		t.Fatalf("-t terminal must not spawn unmatched servers: %#v", res.Started)
	}
	if len(res.Skipped) != 2 {
		t.Fatalf("skipped: %#v", res.Skipped)
	}

	res2 := Discover(context.Background(), DiscoverOpts{
		SingleQuery: true,
		Servers:     servers,
		AllowNames:  ParseToolsets("echo"),
	})
	defer res2.Close()
	if len(res2.Started) != 1 || res2.Started[0] != "echo" {
		t.Fatalf("allow echo: %#v", res2.Started)
	}

	res3 := Discover(context.Background(), DiscoverOpts{
		SingleQuery: true,
		Servers:     servers,
		Getenv: func(k string) string {
			if k == "HERMES_SAFE_MODE" {
				return "1"
			}
			return os.Getenv(k)
		},
	})
	defer res3.Close()
	if len(res3.Started) != 0 {
		t.Fatalf("safe mode must not spawn: %#v", res3.Started)
	}
	if len(res3.Skipped) == 0 || res3.Skipped[0].Reason != "safe mode" {
		t.Fatalf("safe mode typography: %#v", res3.Skipped)
	}
}

func TestParseToolsets(t *testing.T) {
	if ParseToolsets("") != nil || ParseToolsets("all") != nil || ParseToolsets("*,term") != nil {
		t.Fatalf("all-filter should be nil: %#v %#v %#v", ParseToolsets(""), ParseToolsets("all"), ParseToolsets("*,term"))
	}
	got := ParseToolsets(" echo , other ")
	if len(got) != 2 || got[0] != "echo" || got[1] != "other" {
		t.Fatalf("names: %#v", got)
	}
}

func TestDiscoverInvalidHTTPURLTypography(t *testing.T) {
	res := Discover(context.Background(), DiscoverOpts{
		SingleQuery: true,
		Servers:     []Server{{Name: "docs", HasURL: true, URL: "ftp://mcp.example.test"}},
	})
	defer res.Close()
	if len(res.Failed) != 1 || !strings.Contains(res.Failed[0].Reason, "Invalid MCP URL for 'docs':") {
		t.Fatalf("url typography: %#v", res.Failed)
	}
	if strings.Contains(res.Summary(), "ftp://user") {
		t.Fatal("summary leaked unexpected credentials")
	}
}
