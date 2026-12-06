package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSlashPluginRowsFromEntriesFixture(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "plugins")
	write := func(name, body string) {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("testonly-on", "name: testonly-on\nversion: \"1.2\"\n")
	write("testonly-off", "name: testonly-off\nversion: \"0.1\"\n")

	entries := DiscoverUser(home)
	if len(entries) < 2 {
		t.Fatalf("discover %d", len(entries))
	}
	enabled := map[string]struct{}{"testonly-on": {}}
	disabled := map[string]struct{}{"testonly-off": {}}
	loaded := map[string]LoadedPluginInfo{
		"testonly-on": {Tools: 2, Hooks: 1},
	}
	user, bundled := SlashPluginRowsFromEntries(entries, enabled, disabled, nil, root, loaded)
	if bundled != 0 {
		t.Fatalf("bundled %d", bundled)
	}
	if len(user) != 2 {
		t.Fatalf("%d %+v", len(user), user)
	}
	by := map[string]SlashPluginRow{}
	for _, r := range user {
		by[r.Name] = r
	}
	if by["testonly-on"].Status != "enabled" || by["testonly-on"].Tools != 2 || by["testonly-on"].Version != "1.2" {
		t.Fatalf("%+v", by["testonly-on"])
	}
	if by["testonly-off"].Status != "disabled" {
		t.Fatalf("%+v", by["testonly-off"])
	}

	// bundled counting via Source
	user, bundled = SlashPluginRowsFromEntries([]Entry{
		{Name: "u", Source: "user"},
		{Name: "b", Source: "bundled"},
		{Name: "b2", Source: "bundled"},
	}, nil, nil, nil, root, nil)
	if bundled != 2 || len(user) != 1 || user[0].Name != "u" {
		t.Fatalf("%v %d", user, bundled)
	}

	lines := FormatSlashPluginsList(user, bundled, "$HERMES_HOME")
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "User plugins (1):") || !strings.Contains(joined, "(+2 bundled") {
		t.Fatalf("%s", joined)
	}
}
