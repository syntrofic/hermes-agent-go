package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestI18nLanguageRPC(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("HERMES_HOME", h)
	t.Setenv("HERMES_PROFILE", "default")
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	t.Setenv("HERMES_BUNDLED_LOCALES", "")
	dir := filepath.Join(h, "profiles", "blue", "locales")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pl.desktop.yaml"), []byte("hello: cześć\n"), 0600); err != nil {
		t.Fatal(err)
	}
	req := func(local bool, method string, params map[string]any) string {
		c := Conn{LocalOperator: local}
		v := c.HandleRequest(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "i18n." + method, "params": params})
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return string(raw)
	}
	for _, tt := range []struct {
		local  bool
		method string
		params map[string]any
		want   string
	}{
		{true, "languages", map[string]any{}, `"id":"zh-hant"`},
		{true, "catalog", map[string]any{"lang": "zh_HK", "surface": "tui"}, `"lang":"zh-hant"`},
		{true, "catalog", map[string]any{"lang": "zh"}, `"messages":{}`},
		{true, "catalog", map[string]any{"lang": "pl", "surface": "desktop"}, `"lang":"en"`},
		{true, "catalog", map[string]any{"profile": "blue", "lang": "pl", "surface": "desktop"}, `"messages":{"hello":"cześć"}`},
		{false, "catalog", map[string]any{"profile": "blue", "lang": "pl", "surface": "desktop"}, `"error"`},
		{true, "catalog", map[string]any{"surface": "bad"}, `"code":4002`},
		{true, "languages", map[string]any{"profile": "missing"}, `"code":4064`},
	} {
		got := req(tt.local, tt.method, tt.params)
		if !strings.Contains(got, tt.want) {
			t.Errorf("%s want %s got %.140s", tt.method, tt.want, got)
		}
	}
}
