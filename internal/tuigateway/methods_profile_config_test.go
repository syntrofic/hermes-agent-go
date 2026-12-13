package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func configRow(t *testing.T, result map[string]any, title, label string) string {
	t.Helper()
	for _, raw := range result["sections"].([]any) {
		section := raw.(map[string]any)
		if section["title"] != title {
			continue
		}
		for _, rawRow := range section["rows"].([]any) {
			row := rawRow.([]any)
			if row[0] == label {
				return row[1].(string)
			}
		}
	}
	t.Fatalf("row %s/%s missing from %#v", title, label, result)
	return ""
}

func TestConfigGetAndShowKeepProfilesIsolatedAcrossABA(t *testing.T) {
	root := t.TempDir()
	profileB := filepath.Join(root, "profiles", "work")
	if err := os.MkdirAll(profileB, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(home, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".env"), []byte("HERMES_API_KEY=TESTONLY-"+filepath.Base(home)+"-key\nHERMES_BASE_URL=https://"+filepath.Base(home)+".example\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(root, "model:\n  default: model-a\n  provider: openrouter\nagent:\n  reasoning_effort:\n    enabled: true\n    effort: high\n  max_turns: 12\n")
	write(profileB, "model:\n  default: model-b\n  provider: custom\nagent:\n  reasoning_effort:\n    enabled: false\n    effort: high\n  max_turns: 34\n")
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HERMES_API_KEY", "TESTONLY-launch-key")
	t.Setenv("HERMES_BASE_URL", "https://launch.example")
	t.Setenv("HERMES_TUI_MAX_TURNS", "")
	check := func(profile, model, effort, turns, apiKey string) {
		t.Helper()
		show := rpcResult(t, HandleLine(testRPCJSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "config.show", "params": map[string]any{"profile": profile}})))
		if got := configRow(t, show, "Model", "Model"); got != model {
			t.Fatalf("profile %q model = %q", profile, got)
		}
		if got := configRow(t, show, "Agent", "Max Turns"); got != turns {
			t.Fatalf("profile %q max turns = %q", profile, got)
		}
		if got := configRow(t, show, "Model", "API Key"); got != apiKey {
			t.Fatalf("profile %q key mask = %q", profile, got)
		}
		reasoning := rpcResult(t, HandleLine(testRPCJSON(t, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "config.get", "params": map[string]any{"profile": profile, "key": "reasoning"}})))
		if reasoning["value"] != effort {
			t.Fatalf("profile %q reasoning = %#v", profile, reasoning)
		}
		full := rpcResult(t, HandleLine(testRPCJSON(t, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "config.get", "params": map[string]any{"profile": profile, "key": "full"}})))
		raw, _ := json.Marshal(full)
		if strings.Contains(string(raw), "TESTONLY-"+filepath.Base(map[string]string{"default": root, "work": profileB}[profile])+"-key") {
			t.Fatalf("profile %q leaked key in full config: %s", profile, raw)
		}
	}
	check("default", "model-a", "high", "12", "****-key")
	check("work", "model-b", "none", "34", "****-key")
	check("default", "model-a", "high", "12", "****-key")
}

func testRPCJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
