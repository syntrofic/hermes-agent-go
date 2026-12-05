package plugins_test

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

func TestParsePackFromFixtureTextNoNetwork(t *testing.T) {
	sha := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	text := "pack:\n  name: TESTONLY-nested\n  description: d\n" +
		"plugins:\n  - repo: github:TESTONLY/demo\n    ref: " + sha + "\n"
	pack, err := plugins.ParsePack(text, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if pack.Name != "TESTONLY-nested" || pack.Plugins[0].Repo != "TESTONLY/demo" {
		t.Fatalf("%+v", pack)
	}
	// secret-shaped config key refused — message names the key, not a secret value
	_, err = plugins.ParsePack("name: x\nplugins:\n  - name: a\n    ref: "+sha+"\nconfig:\n  a:\n    api_key: ignored\n", "sec")
	if err == nil || !strings.Contains(err.Error(), "api_key") || !strings.Contains(err.Error(), "secrets never travel") {
		t.Fatalf("%v", err)
	}
}
