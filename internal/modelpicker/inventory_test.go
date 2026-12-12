package modelpicker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestModelPickerMatchOfficial(t *testing.T) {
	var cases []struct {
		Config                                  json.RawMessage
		Env                                     map[string]string
		Options, Explicit, Info, Auxiliary, Moa record
	}
	b, err := os.ReadFile("testdata/model_picker.json")
	if err != nil || json.Unmarshal(b, &cases) != nil || len(cases) != 7 {
		t.Fatal("invalid fixture")
	}
	for _, spec := range catalog.Registry {
		for _, env := range spec.Env {
			t.Setenv(env, "")
		}
	}
	t.Setenv("OPENROUTER_API_KEY", "")
	for index, item := range cases {
		root := t.TempDir()
		t.Setenv("HOME", root)
		t.Setenv("HERMES_HOME", root)
		env := ""
		for k, v := range item.Env {
			env += k + "=" + v + "\n"
		}
		if os.WriteFile(filepath.Join(root, "config.yaml"), item.Config, 0600) != nil || os.WriteFile(filepath.Join(root, ".env"), []byte(env), 0600) != nil {
			t.Fatal("seed")
		}
		inv, err := Load(root, Options{})
		if err != nil {
			t.Fatal(err)
		}
		compare := func(name string, got any, expected record) {
			b, _ := json.Marshal(got)
			var value record
			if json.Unmarshal(b, &value) != nil {
				t.Fatal("invalid payload")
			}
			if !reflect.DeepEqual(value, expected) {
				for key, want := range expected {
					if !reflect.DeepEqual(value[key], want) {
						t.Errorf("case %d %s.%s mismatch", index, name, key)
					}
				}
			}
		}
		compare("options", inv.Payload(Options{}), item.Options)
		compare("explicit", inv.Payload(Options{ExplicitOnly: true}), item.Explicit)
		compare("info", inv.Info(), item.Info)
		compare("auxiliary", inv.Auxiliary(), item.Auxiliary)
		raw := config.NormalizeMoaConfig(inv.Config.M["moa"])
		compare("moa", json.RawMessage(pyval.JSONDumps(raw)), item.Moa)
	}
}
