package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestOracleTUIConfigSet(t *testing.T) {
	replayOracleTUISuite(t, "tui_config_set", nil)
}

func TestConfigSetThemeWritesAndUnknown(t *testing.T) {
	hh := t.TempDir()
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("HOME", filepath.Join(hh, "u"))
	os.MkdirAll(filepath.Join(hh, "u"), 0o755)

	b, _ := json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":1,"method":"config.set","params":{"key":"theme","value":"dark"}}`))
	var resp map[string]any
	json.Unmarshal(b, &resp)
	res := resp["result"].(map[string]any)
	if res["key"] != "theme" || res["value"] != "dark" {
		t.Fatalf("%s", b)
	}
	raw, _ := os.ReadFile(filepath.Join(hh, "config.yaml"))
	if !containsAll(string(raw), "tui_theme", "dark") {
		t.Fatalf("config.yaml %s", raw)
	}

	b, _ = json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":2,"method":"config.set","params":{"key":"theme","value":"neon"}}`))
	json.Unmarshal(b, &resp)
	errObj := resp["error"].(map[string]any)
	if errObj["code"].(float64) != 4002 {
		t.Fatalf("%s", b)
	}

	b, _ = json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":3,"method":"config.set","params":{"key":"nope","value":"x"}}`))
	json.Unmarshal(b, &resp)
	errObj = resp["error"].(map[string]any)
	if errObj["message"] != "unknown config key: nope" {
		t.Fatalf("%s", b)
	}
}

func TestConfigSetModelNeedsSession(t *testing.T) {
	hh := t.TempDir()
	t.Setenv("HERMES_HOME", hh)
	b, _ := json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":1,"method":"config.set","params":{"key":"model","value":"x"}}`))
	var resp map[string]any
	json.Unmarshal(b, &resp)
	errObj := resp["error"].(map[string]any)
	if errObj["code"].(float64) != 4001 || errObj["message"] != modelNeedsSessionMsg {
		t.Fatalf("%s", b)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !containsStr(s, p) {
			return false
		}
	}
	return true
}

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		func() bool {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		}())
}
