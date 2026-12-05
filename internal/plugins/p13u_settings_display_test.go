package plugins

import (
	"strings"
	"testing"
)

func TestHumanizeKeyParity(t *testing.T) {
	cases := map[string]string{
		"maps_api_key":    "Maps API key",
		"webhookURL":      "Webhook URL",
		"oauth_client_id": "OAuth client ID",
		"tts_voice":       "TTS voice",
		"maxRetries":      "Max retries",
		"https_proxy":     "HTTPS proxy",
		"xmlIds":          "XML IDs",
	}
	for in, want := range cases {
		if got := HumanizeKey(in); got != want {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestDisplayValueAndRow(t *testing.T) {
	if DisplayValue(map[string]any{"masked": true, "has_value": true}) != "set" {
		t.Fatal("set")
	}
	if DisplayValue(map[string]any{"masked": true}) != "not set" {
		t.Fatal("secret unset")
	}
	if DisplayValue(map[string]any{"value": true}) != "on" || DisplayValue(map[string]any{"value": false}) != "off" {
		t.Fatal("bool")
	}
	if DisplayValue(map[string]any{"value": []any{"a", 1}}) != `["a",1]` && DisplayValue(map[string]any{"value": []any{"a", 1}}) != `["a", 1]` {
		// json.Marshal has no spaces
		got := DisplayValue(map[string]any{"value": []any{"a", 1}})
		if got != `["a",1]` {
			t.Fatalf("%q", got)
		}
	}
	row := SettingsFieldRow(map[string]any{"label": "API key", "masked": true, "has_value": false, "required": true})
	if row != "API key: not set  (required)" {
		t.Fatalf("%q", row)
	}
}

func TestMissingRequiredAndParseJSON(t *testing.T) {
	fields := []map[string]any{
		{"label": "Name", "required": true, "value": ""},
		{"label": "Token", "required": true, "masked": true, "has_value": true},
		{"label": "Env", "required": true, "type": "env", "has_value": false},
		{"label": "Opt", "required": false, "value": nil},
	}
	got := MissingRequiredLabels(fields)
	if len(got) != 2 || got[0] != "Name" || got[1] != "Env" {
		t.Fatalf("%v", got)
	}
	v, err := ParseJSONSettingValue(`[1, "x", true]`)
	if err != nil {
		t.Fatal(err)
	}
	list, ok := v.([]any)
	if !ok || len(list) != 3 {
		t.Fatalf("%v", v)
	}
	_, err = ParseJSONSettingValue("not-json")
	if err == nil || !strings.Contains(err.Error(), "not valid JSON or YAML") && !strings.Contains(err.Error(), "expected a list") {
		// bare string parses as yaml string → expected list/mapping
		if err == nil || !strings.Contains(err.Error(), "expected a list") {
			t.Fatalf("%v", err)
		}
	}
	_, err = ParseJSONSettingValue("2020-01-01")
	if err == nil {
		t.Fatal("date should fail json roundtrip or type check")
	}
}

func TestSettingsFieldTypeAndSecretEnv(t *testing.T) {
	if SettingsFieldType(map[string]any{"type": "int"}) != "number" {
		t.Fatal("number")
	}
	if SettingsFieldType(map[string]any{"type": "str", "choices": []any{"a"}}) != "enum" {
		t.Fatal("enum")
	}
	if SettingsFieldType(map[string]any{"type": "secret"}) != "secret" {
		t.Fatal("secret")
	}
	got := SecretEnvName("image_gen/fal", "api_key", map[string]any{})
	if got != "IMAGE_GEN_FAL_API_KEY" {
		t.Fatalf("%q", got)
	}
	got = SecretEnvName("x", "k", map[string]any{"env": "CUSTOM_ENV"})
	if got != "CUSTOM_ENV" {
		t.Fatalf("%q", got)
	}
}
