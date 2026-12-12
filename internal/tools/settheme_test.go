package tools

import "testing"

func TestSetThemeDesktopOnly(t *testing.T) {
	SetThemeCallback = nil
	got := SetTheme(map[string]any{"mode": "dark"}, Env{})
	want := officialJSON(map[string]any{"error": setThemeDesktopOnly})
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	if Dispatch("set_theme", `{"mode":"dark"}`, Env{}) != want {
		t.Fatalf("dispatch: %s", Dispatch("set_theme", `{"mode":"dark"}`, Env{}))
	}
}
