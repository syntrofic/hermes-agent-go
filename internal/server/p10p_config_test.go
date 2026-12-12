package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const fixtureConfigKey = "TESTONLY-config-api-key-value"
const fixtureExpandedKey = "TESTONLY-expanded-config-value"
const fixtureEnvName = "TESTONLY_FIXTURE_CONFIG_KEY"

func TestConfigRequiresToken(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()

	code, body := get(t, base+"/api/config", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", code)
	}
	assertUnauthorizedTypography(t, body)

	code, body = get(t, base+"/api/config", map[string]string{SessionHeaderName: "TESTONLY-p10p-wrong-token"})
	if code != http.StatusUnauthorized {
		t.Fatalf("wrong token: want 401, got %d", code)
	}
	assertUnauthorizedTypography(t, body)

	// Public config routes stay public; other token-gated routes stay gated.
	code, _ = get(t, base+"/api/config/defaults", nil)
	if code != 200 {
		t.Fatalf("defaults must stay public: %d", code)
	}
	code, _ = get(t, base+"/api/config/schema", nil)
	if code != 200 {
		t.Fatalf("schema must stay public: %d", code)
	}
	code, _ = get(t, base+"/api/health", nil)
	if code != 200 {
		t.Fatalf("health broken: %d", code)
	}
	code, _ = get(t, base+"/api/status", nil)
	if code != 200 {
		t.Fatalf("status broken: %d", code)
	}
	code, _ = get(t, base+"/api/sessions", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("sessions must stay token-gated: %d", code)
	}
	code, _ = get(t, base+"/api/host/identity", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("identity must stay token-gated: %d", code)
	}
	code, _ = get(t, base+"/api/health/idle", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("idle must stay token-gated: %d", code)
	}
}

func TestConfigDefaultedRecordTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/config", tokenHeader())
	if code != 200 {
		t.Fatalf("GET /api/config %d", code)
	}
	got, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	gm, ok := got.(*pyval.Map)
	if !ok {
		t.Fatalf("root %T", got)
	}
	if _, ok := gm.Get("_config_version"); ok {
		t.Fatal("GET /api/config must strip underscore keys")
	}
	if len(gm.Keys) == 0 || gm.Keys[len(gm.Keys)-1] != "model_context_length" {
		t.Fatal("model_context_length typography: virtual field must be last on a defaulted record")
	}
	if v, _ := gm.Get("model_context_length"); v != int64(0) {
		t.Fatalf("model_context_length typography got %v (%T)", v, v)
	}
	if v, _ := gm.Get("model"); v != "" {
		t.Fatalf("default model typography %v", v)
	}

	want, err := expectedDefaultedConfigJSON()
	if err != nil {
		t.Fatal(err)
	}
	assertTypography(t, body, want)

	// ?profile=current is the official current-profile alias.
	code, body = get(t, base+"/api/config?profile=current", tokenHeader())
	if code != 200 {
		t.Fatalf("profile=current %d", code)
	}
	assertTypography(t, body, want)

	code, body = get(t, base+"/api/config?include_defaults=true", tokenHeader())
	if code != 200 {
		t.Fatalf("include_defaults=true %d", code)
	}
	assertTypography(t, body, want)

	code, body = get(t, base+"/api/config?include_defaults=false", tokenHeader())
	if code != 200 {
		t.Fatalf("include_defaults=false %d", code)
	}
	rawWant, err := compactJSON(config.StripInternalKeys(config.NormalizeForWeb(pyval.NewMap())))
	if err != nil {
		t.Fatal(err)
	}
	assertTypography(t, body, rawWant)
	raw, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	rm := raw.(*pyval.Map)
	if len(rm.Keys) != 1 || rm.Keys[0] != "model_context_length" {
		t.Fatal("raw empty typography must be only model_context_length")
	}
}

func TestConfigQueryTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	code, body := get(t, base+"/api/config?include_defaults=maybe", hdr)
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("include_defaults typography: want 422, got %d", code)
	}
	var wrap map[string]any
	if err := json.Unmarshal(body, &wrap); err != nil {
		t.Fatal(err)
	}
	details, _ := wrap["detail"].([]any)
	if len(details) == 0 {
		t.Fatal("include_defaults 422 typography: missing detail")
	}
	item, _ := details[0].(map[string]any)
	if item["type"] != "bool_parsing" {
		t.Fatalf("bool type typography %v", item["type"])
	}
	loc, _ := item["loc"].([]any)
	if len(loc) < 2 || loc[0] != "query" || loc[1] != "include_defaults" {
		t.Fatalf("bool loc typography %v", item["loc"])
	}

	code, body = get(t, base+"/api/config?profile=nope", hdr)
	if code != http.StatusNotFound {
		t.Fatalf("unknown profile: want 404, got %d", code)
	}
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != "Profile 'nope' does not exist." {
		t.Fatal("unknown profile typography")
	}
}

func TestConfigNormalizeAndEnvTypography(t *testing.T) {
	srv := startLoopback(t)
	t.Setenv(fixtureEnvName, fixtureExpandedKey)
	homeDir := home.Dir()
	path := filepath.Join(homeDir, "config.yaml")
	yaml := "" +
		"model:\n" +
		"  default: fixture-model\n" +
		"  name: ignored-name\n" +
		"  context_length: 8192\n" +
		"custom_providers:\n" +
		"  - name: fixture-provider\n" +
		"    api_key: ${" + fixtureEnvName + "}\n" +
		"    literal_key: " + fixtureConfigKey + "\n" +
		"agent:\n" +
		"  max_turns: 3\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	code, body := get(t, base+"/api/config", tokenHeader())
	if code != 200 {
		t.Fatalf("GET /api/config %d", code)
	}
	got, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	gm := got.(*pyval.Map)
	if v, _ := gm.Get("model"); v != "fixture-model" {
		t.Fatal("dict model typography: default must win")
	}
	if v, _ := gm.Get("model_context_length"); v != int64(8192) {
		t.Fatal("model_context_length typography from dict model")
	}
	if _, ok := gm.Get("_config_version"); ok {
		t.Fatal("merged record must strip _config_version")
	}
	agent, _ := gm.Get("agent")
	am, _ := agent.(*pyval.Map)
	if am == nil {
		t.Fatal("agent typography missing")
	}
	if v, _ := am.Get("max_turns"); v != int64(3) {
		t.Fatal("user override typography")
	}

	providers, _ := gm.Get("custom_providers")
	list, _ := providers.([]any)
	if len(list) != 1 {
		t.Fatal("custom_providers typography")
	}
	row, _ := list[0].(*pyval.Map)
	if row == nil {
		t.Fatal("custom_providers row typography")
	}
	// Official GET /api/config does not apply redact_config_value (PUT round-trip).
	// Fixtures are TESTONLY; do not print the values.
	gotExpanded, _ := row.Get("api_key")
	gotLiteral, _ := row.Get("literal_key")
	if gotExpanded != fixtureExpandedKey {
		t.Fatal("official GET typography must expand ${VAR} (TESTONLY fixture mismatch)")
	}
	if gotLiteral != fixtureConfigKey {
		t.Fatal("official GET typography does not redact secret-shaped keys (TESTONLY fixture mismatch)")
	}
	if bytes.Contains(body, []byte(config.MaskSecret(fixtureConfigKey))) && !bytes.Contains(body, []byte(fixtureConfigKey)) {
		t.Fatal("official GET typography must not invent mask_secret on this path")
	}

	code, body = get(t, base+"/api/config?include_defaults=false", tokenHeader())
	if code != 200 {
		t.Fatalf("raw GET %d", code)
	}
	raw, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	rm := raw.(*pyval.Map)
	if _, ok := rm.Get("max_live_sessions"); ok {
		t.Fatal("include_defaults=false must not merge DEFAULT_CONFIG")
	}
	if v, _ := rm.Get("model"); v != "fixture-model" {
		t.Fatal("raw dict model typography")
	}
	if v, _ := rm.Get("model_context_length"); v != int64(8192) {
		t.Fatal("raw model_context_length typography")
	}
	plist, _ := rm.M["custom_providers"].([]any)
	prow, _ := plist[0].(*pyval.Map)
	// Official read_raw_config does not expand ${VAR}.
	if v, _ := prow.Get("api_key"); v != "${"+fixtureEnvName+"}" {
		t.Fatal("raw GET typography must leave ${VAR} unexpanded")
	}

	// A PUT requires a ConfigUpdate body. Other methods still require a token.
	req, err := http.NewRequest(http.MethodPut, base+"/api/config", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(SessionHeaderName, fixtureToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("PUT typography %d", resp.StatusCode)
	}
	req, err = http.NewRequest(http.MethodPost, base+"/api/config", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST without token typography %d", resp.StatusCode)
	}
}

func expectedDefaultedConfigJSON() ([]byte, error) {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		return nil, err
	}
	return compactJSON(config.StripInternalKeys(config.NormalizeForWeb(cfg)))
}

func assertUnauthorizedTypography(t *testing.T, body []byte) {
	t.Helper()
	var errBody map[string]any
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != "Unauthorized" {
		t.Fatal("401 typography")
	}
}

func assertTypography(t *testing.T, got, want []byte) {
	t.Helper()
	if bytes.Equal(got, want) {
		return
	}
	// Never print bodies that may contain TESTONLY fixtures or redacted-looking text.
	t.Fatalf("JSON typography mismatch (len got=%d want=%d)", len(got), len(want))
}
