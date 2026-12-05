package plugins

import (
	"strings"
	"testing"
)

func TestRepoNameFromURLParity(t *testing.T) {
	cases := map[string]string{
		"https://github.com/org/my-plugin.git": "my-plugin",
		"https://github.com/org/my-plugin/":    "my-plugin",
		"git@github.com:org/foo.git":           "foo",
		"ssh://git@host/a/b.git":               "b",
		"":                                     "",
	}
	for in, want := range cases {
		if got := RepoNameFromURL(in); got != want {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestDesktopFolderNameParity(t *testing.T) {
	url := "https://github.com/o/repo.git"
	cases := map[string]string{
		"":                  "repo",
		"plugins/foo":       "foo",
		"plugins/foo/desktop": "foo",
		"a/./b":             "b",
		"desktop":           "repo",
		`x\y\z`:             "z",
	}
	for sub, want := range cases {
		if got := DesktopFolderName(url, sub); got != want {
			t.Fatalf("%q: got %q want %q", sub, got, want)
		}
	}
}

func TestGatewayReloadHintTypography(t *testing.T) {
	got := GatewayReloadHint(map[string]any{"reloaded": true}, "demo")
	if !strings.Contains(got, "unloaded demo") || !strings.Contains(got, "hermes gateway restart") {
		t.Fatalf("%q", got)
	}
	got = GatewayReloadHint(map[string]any{"error": "busy"}, "demo")
	if !strings.Contains(got, "refused") || !strings.Contains(got, "busy") {
		t.Fatalf("%q", got)
	}
	got = GatewayReloadHint(nil, "demo")
	if !strings.HasPrefix(got, "No running gateway answered.") {
		t.Fatalf("%q", got)
	}
}

func TestDependencyRestartHintTypography(t *testing.T) {
	got := DependencyRestartHint([]string{"foo", "bar"}, []string{"gateway", "backend"}, false)
	if !strings.Contains(got, "not installed") || !strings.Contains(got, "hermes pm repair") {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(got, "hermes gateway restart") || !strings.Contains(got, "desktop app") {
		t.Fatalf("%q", got)
	}
	got = DependencyRestartHint([]string{"foo"}, []string{"gateway"}, true)
	if !strings.Contains(got, "were installed after") {
		t.Fatalf("%q", got)
	}
}

func TestActivationHintTypography(t *testing.T) {
	// no gateway, no details → empty
	if ActivationHint(map[string]any{}, false) != "" {
		t.Fatal("empty")
	}
	// gateway present, not reloaded → restart hint
	got := ActivationHint(map[string]any{}, true)
	if !strings.Contains(got, "Restart the gateway") {
		t.Fatalf("%q", got)
	}
	got = ActivationHint(map[string]any{
		"gateway_reloaded": true,
		"activation": map[string]any{
			"activated_now": map[string]any{"hooks": []any{"h"}},
			"deferred":      map[string]any{"tools": []any{"t"}},
		},
	}, true)
	if !strings.Contains(got, "Gateway reloaded plugins —") || !strings.Contains(got, "tools (next session)") {
		t.Fatalf("%q", got)
	}
	got = ActivationHint(map[string]any{
		"activation": map[string]any{"load_error": "TESTONLY-import"},
	}, false)
	if !strings.Contains(got, "failed to load (TESTONLY-import)") {
		t.Fatalf("%q", got)
	}
}
