package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestSchemaCurrentAliasesKeepFrozenTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()

	for _, q := range []string{"", "?profile=", "?profile=current", "?profile=CURRENT"} {
		code, body := get(t, base+"/api/config/schema"+q, nil)
		if code != http.StatusOK {
			t.Fatalf("current alias typography %q: %d", q, code)
		}
		if !bytes.Equal(body, officialConfigSchemaJSON) {
			t.Fatalf("current alias typography %q drifted from official frozen schema", q)
		}
		if !bytes.Contains(body, []byte("`hermes auth add <provider>`")) {
			t.Fatal("schema typography escaped official <provider> description")
		}
	}

	code, body := get(t, base+"/api/config/defaults", nil)
	if code != http.StatusOK || !bytes.Equal(body, officialConfigDefaultsJSON) {
		t.Fatal("public defaults typography drifted")
	}

	// Token is accepted on the public schema path.
	code, body = get(t, base+"/api/config/schema", tokenHeader())
	if code != http.StatusOK || !bytes.Equal(body, officialConfigSchemaJSON) {
		t.Fatal("schema typography with token drifted")
	}

	// Token-gated GET /api/config and sessions typography stay unchanged.
	code, _ = get(t, base+"/api/config", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("config without token typography %d", code)
	}
	code, _ = get(t, base+"/api/config", tokenHeader())
	if code != http.StatusOK {
		t.Fatalf("config with token typography %d", code)
	}
	code, body = get(t, base+"/api/sessions", tokenHeader())
	if code != http.StatusServiceUnavailable {
		t.Fatalf("sessions typography %d %s", code, body)
	}
}

func TestSchemaProfileQueryTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	root := home.Dir()

	code, body := get(t, base+"/api/config/schema?profile=nope", nil)
	if code != http.StatusNotFound {
		t.Fatalf("unknown typography %d", code)
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != "Profile 'nope' does not exist." {
		t.Fatal("unknown profile typography")
	}
	if _, err := os.Lstat(filepath.Join(root, "profiles", "nope")); !os.IsNotExist(err) {
		t.Fatal("unknown profile typography created a directory")
	}

	code, body = get(t, base+"/api/config/schema?profile=Default", nil)
	if code != http.StatusBadRequest {
		t.Fatalf("mixed-case typography %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != officialValidateProfileName("Default") {
		t.Fatal("config schema validates the name as given")
	}

	code, body = get(t, base+"/api/config/schema?profile=tmp", nil)
	if code != http.StatusBadRequest {
		t.Fatalf("reserved typography %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != officialValidateProfileName("tmp") {
		t.Fatal("reserved profile typography")
	}

	// Official _is_current_profile is only None/""/"current"; the string "none"
	// is a named id and 404s when it is not a live profile.
	code, body = get(t, base+"/api/config/schema?profile=none", nil)
	if code != http.StatusNotFound {
		t.Fatalf("none typography %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != "Profile 'none' does not exist." {
		t.Fatal("none is not a current alias typography")
	}
}

func TestSchemaProfileOverlayTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	altHome := seedFixtureProfile(t, fixtureProfileName)
	writeFixtureSchemaConfig(t, altHome)

	code, body := get(t, base+"/api/config/schema?profile="+fixtureProfileName, nil)
	if code != http.StatusOK {
		t.Fatalf("known fixture typography %d", code)
	}
	if bytes.Equal(body, officialConfigSchemaJSON) {
		t.Fatal("known fixture typography did not overlay dynamic options")
	}
	if bytes.Contains(body, []byte(`\u003cprovider\u003e`)) {
		t.Fatal("overlay typography used HTML escapes")
	}
	if !bytes.Contains(body, []byte("`hermes auth add <provider>`")) {
		t.Fatal("overlay typography escaped official <provider> description")
	}

	root, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := root.(*pyval.Map).Get("fields")
	fm := fields.(*pyval.Map)
	order, _ := root.(*pyval.Map).Get("category_order")
	officialFields, officialOrder, err := loadOfficialSchemaFields()
	if err != nil {
		t.Fatal(err)
	}
	if !stringListEqual(asStringSlice(t, order), asStringSlice(t, officialOrder)) {
		t.Fatal("category_order typography drifted")
	}
	if len(fm.Keys) != len(officialFields.Keys) {
		t.Fatal("overlay typography changed official field key set")
	}
	for i, k := range officialFields.Keys {
		if fm.Keys[i] != k {
			t.Fatal("overlay typography reordered official field keys")
		}
	}

	tts := fieldOptions(t, fm, "tts.provider")
	wantTTS := append([]string{}, schemaSelectOptions(officialFields, "tts.provider")...)
	wantTTS = append(wantTTS, "testonly-voice", "testonly-legacy", "testonly-current-tts")
	if !stringListEqual(tts, wantTTS) {
		t.Fatalf("tts.provider overlay typography %v", tts)
	}
	mem := fieldOptions(t, fm, "memory.provider")
	if !stringListEqual(mem, []string{"", "testonly-diskmem", "testonly-mem"}) {
		t.Fatalf("memory.provider overlay typography %v", mem)
	}
	tb := fieldOptions(t, fm, "terminal.backend")
	if !stringListEqual(tb, schemaSelectOptions(officialFields, "terminal.backend")) {
		t.Fatal("terminal.backend typography drifted without a registry")
	}

	// Process-home schema stays the frozen official typography.
	code, body = get(t, base+"/api/config/schema", nil)
	if code != http.StatusOK || !bytes.Equal(body, officialConfigSchemaJSON) {
		t.Fatal("process-home schema typography drifted after fixture overlay")
	}

	// Token-gated GET /api/config on the fixture profile stays available.
	code, cfgBody := get(t, base+"/api/config?profile="+fixtureProfileName, tokenHeader())
	if code != http.StatusOK {
		t.Fatalf("fixture config typography %d", code)
	}
	cfg, err := pyval.FromJSON(cfgBody)
	if err != nil {
		t.Fatal(err)
	}
	provider, _ := cfg.(*pyval.Map).Get("tts")
	if provider == nil {
		t.Fatal("fixture config typography missing tts")
	}
}

func writeFixtureSchemaConfig(t *testing.T, altHome string) {
	t.Helper()
	cfg := []byte(`tts:
  provider: testonly-current-tts
  providers:
    testonly-voice:
      command: echo TESTONLY-tts
    elevenlabs:
      command: echo should-be-excluded
    skipped:
      type: http
      command: echo no
  testonly-legacy:
    type: command
    command: echo TESTONLY-legacy
memory:
  provider: testonly-mem
`)
	if err := os.WriteFile(filepath.Join(altHome, "config.yaml"), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	plugin := filepath.Join(altHome, "plugins", "testonly-diskmem")
	if !withinRoot(altHome, plugin) {
		t.Fatal("fixture plugin path escaped the profile home")
	}
	if err := os.MkdirAll(plugin, 0o700); err != nil {
		t.Fatal(err)
	}
	initSrc := []byte("# TESTONLY memory provider fixture\nclass Fixture(MemoryProvider):\n    pass\n")
	if err := os.WriteFile(filepath.Join(plugin, "__init__.py"), initSrc, 0o600); err != nil {
		t.Fatal(err)
	}
	skipped := filepath.Join(altHome, "plugins", "_hidden")
	if err := os.MkdirAll(skipped, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skipped, "__init__.py"), []byte("class X(MemoryProvider):\n    pass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fieldOptions(t *testing.T, fields *pyval.Map, key string) []string {
	t.Helper()
	opts := schemaSelectOptions(fields, key)
	if opts == nil {
		t.Fatalf("missing official select options for %s", key)
	}
	return opts
}

func asStringSlice(t *testing.T, v any) []string {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatal("category_order typography")
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			t.Fatal("category_order typography")
		}
		out = append(out, s)
	}
	return out
}
