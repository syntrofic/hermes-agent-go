package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestPortableTimeoutRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		to   any
	}{
		{"bool", true},
		{"zero", float64(0)},
		{"neg", float64(-1)},
		{"str", "1000"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := writePortableMCP(t, "to-"+c.name, map[string]any{
				"trade": map[string]any{"type": "stdio", "command": "python"},
			}, map[string]any{
				"trade": map[string]any{"timeout": c.to},
			})
			rep := plugins.ValidatePluginDir(dir)
			out := plugins.FormatValidate(rep)
			want := "timeout must be positive seconds within the platform wait limit"
			if rep.OK() || !strings.Contains(out, want) {
				t.Fatalf("want timeout fail, OK=%v out=%q", rep.OK(), out)
			}
		})
	}
}

func TestPortableTimeoutAcceptsPositive(t *testing.T) {
	dir := writePortableMCP(t, "to-ok", map[string]any{
		"slow": map[string]any{"type": "stdio", "command": "python"},
	}, map[string]any{
		"slow": map[string]any{"timeout": float64(1000), "trust": "untrusted"},
	})
	rep := plugins.ValidatePluginDir(dir)
	if !rep.OK() {
		t.Fatalf("want pass: %s", plugins.FormatValidate(rep))
	}
	foundTrust := false
	for _, c := range rep.Checks {
		if c.Name == "server trust: slow" && c.OK {
			foundTrust = true
		}
	}
	if !foundTrust {
		t.Fatalf("trust check missing: %s", plugins.FormatValidate(rep))
	}
}

func TestPortableSSEInvalidRemoteEntry(t *testing.T) {
	dir := writePortableMCP(t, "sse-bad", map[string]any{
		"bad": map[string]any{"type": "sse"}, // no url
	}, nil)
	rep := plugins.ValidatePluginDir(dir)
	want := "mcp:bad: invalid remote entry"
	found := false
	for _, w := range rep.Warnings {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("want %q in %v", want, rep.Warnings)
	}
}

func TestPortableSSEStillUnsupportedWhenWellFormed(t *testing.T) {
	dir := writePortableMCP(t, "sse-ok-shape", map[string]any{
		"bad": map[string]any{"type": "sse", "url": "http://127.0.0.1:9"},
	}, nil)
	rep := plugins.ValidatePluginDir(dir)
	want := "mcp:bad: portable sse transport is not supported"
	found := false
	for _, w := range rep.Warnings {
		if w == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("want %q in %v", want, rep.Warnings)
	}
}
