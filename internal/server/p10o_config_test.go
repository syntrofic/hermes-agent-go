package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestConfigDefaultsAndSchemaArePublic(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()

	code, body := get(t, base+"/api/config/defaults", nil)
	if code != http.StatusOK {
		t.Fatalf("defaults without token: want 200, got %d %s", code, body)
	}
	if !bytes.Equal(body, officialConfigDefaultsJSON) {
		t.Fatalf("defaults typography drifted from official v0.23.6 DEFAULT_CONFIG JSON")
	}

	code, body = get(t, base+"/api/config/schema", nil)
	if code != http.StatusOK {
		t.Fatalf("schema without token: want 200, got %d %s", code, body)
	}
	if !bytes.Equal(body, officialConfigSchemaJSON) {
		t.Fatalf("schema typography drifted from official v0.23.6 CONFIG_SCHEMA JSON")
	}
	// Official schema description typography keeps literal <provider>, not a Go HTML escape.
	if !bytes.Contains(body, []byte("`hermes auth add <provider>`")) {
		t.Fatal("schema typography escaped official <provider> description")
	}
	if bytes.Contains(body, []byte(`\u003cprovider\u003e`)) {
		t.Fatal("schema typography used HTML escapes")
	}

	// Token is accepted but not required (PUBLIC_API_PATHS).
	code, _ = get(t, base+"/api/config/defaults", tokenHeader())
	if code != 200 {
		t.Fatalf("defaults with token: %d", code)
	}
	code, _ = get(t, base+"/api/config/schema", tokenHeader())
	if code != 200 {
		t.Fatalf("schema with token: %d", code)
	}

	// Existing public and token-gated routes stay as they were.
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

func TestConfigDefaultsMatchesShippedDEFAULT_CONFIG(t *testing.T) {
	official, err := pyval.FromJSON(officialConfigDefaultsJSON)
	if err != nil {
		t.Fatal(err)
	}
	got := config.Defaults()
	if !pyvalEqual(official, got) {
		t.Fatal("embedded official GET /api/config/defaults body != config.Defaults()")
	}
}

func TestConfigSchemaShapeTypography(t *testing.T) {
	var page struct {
		Fields        map[string]map[string]any `json:"fields"`
		CategoryOrder []string                  `json:"category_order"`
	}
	dec := json.NewDecoder(bytes.NewReader(officialConfigSchemaJSON))
	dec.UseNumber()
	if err := dec.Decode(&page); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(page.CategoryOrder, OfficialCategoryOrder) {
		t.Fatalf("category_order typography %#v", page.CategoryOrder)
	}
	if len(page.Fields) != 929 {
		t.Fatalf("field count typography: want 929, got %d", len(page.Fields))
	}
	// Preserve official insertion order: model, then virtual model_context_length.
	keys := jsonObjectKeys(t, officialConfigSchemaJSON, "fields")
	mi, mci := indexOf(keys, "model"), indexOf(keys, "model_context_length")
	if mi < 0 || mci != mi+1 {
		t.Fatalf("model_context_length must follow model, model@%d ctx@%d", mi, mci)
	}
	model := page.Fields["model"]
	if model["type"] != "string" || model["category"] != "general" {
		t.Fatalf("model typography %#v", model)
	}
	if model["description"] != "Default model (e.g. anthropic/claude-sonnet-4.6)" {
		t.Fatalf("model description typography %#v", model["description"])
	}
	ctx := page.Fields["model_context_length"]
	if ctx["type"] != "number" || ctx["category"] != "general" {
		t.Fatalf("model_context_length typography %#v", ctx)
	}
	mem := page.Fields["memory.provider"]
	opts, _ := mem["options"].([]any)
	if mem["type"] != "select" || mem["category"] != "memory" || len(opts) != 1 || opts[0] != "" {
		t.Fatalf("memory.provider typography %#v", mem)
	}
	tz := page.Fields["timezone"]
	tzOpts, _ := tz["options"].([]any)
	if tz["type"] != "select" || tz["searchable"] != true || tz["clearable"] != true {
		t.Fatalf("timezone typography %#v", tz)
	}
	if len(tzOpts) == 0 || tzOpts[0] != "Africa/Abidjan" {
		t.Fatalf("timezone options typography head %#v", tzOpts[:min(3, len(tzOpts))])
	}
	if !containsAny(tzOpts, "UTC") || !containsAny(tzOpts, "Asia/Shanghai") {
		t.Fatal("timezone options missing UTC or Asia/Shanghai")
	}

	// Writes stay unimplemented (no model / no config mutation).
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	for _, path := range []string{"/api/config/defaults", "/api/config/schema"} {
		req, err := http.NewRequest(http.MethodPost, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("POST %s typography %d", path, resp.StatusCode)
		}
	}
}

func jsonObjectKeys(t *testing.T, raw []byte, field string) []string {
	t.Helper()
	v, err := pyval.FromJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	root, ok := v.(*pyval.Map)
	if !ok {
		t.Fatalf("schema root %T", v)
	}
	fields, _ := root.Get(field)
	fm, ok := fields.(*pyval.Map)
	if !ok {
		t.Fatalf("fields %T", fields)
	}
	return append([]string(nil), fm.Keys...)
}

func indexOf(keys []string, want string) int {
	for i, k := range keys {
		if k == want {
			return i
		}
	}
	return -1
}

func containsAny(opts []any, want string) bool {
	for _, o := range opts {
		if o == want {
			return true
		}
	}
	return false
}

func pyvalEqual(a, b any) bool {
	switch av := a.(type) {
	case *pyval.Map:
		bv, ok := b.(*pyval.Map)
		if !ok || len(av.Keys) != len(bv.Keys) {
			return false
		}
		// Values must match; HTTP typography also preserves official key order.
		for i, k := range av.Keys {
			if bv.Keys[i] != k {
				return false
			}
			left, _ := av.Get(k)
			right, _ := bv.Get(k)
			if !pyvalEqual(left, right) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !pyvalEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(normalizeNum(a), normalizeNum(b))
	}
}

func normalizeNum(v any) any {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
		f, _ := n.Float64()
		return f
	default:
		return v
	}
}

func TestPublicConfigGoldensHaveNoTestTokens(t *testing.T) {
	// Public goldens are static official defaults/schema and must not carry tokens.
	for _, raw := range [][]byte{officialConfigDefaultsJSON, officialConfigSchemaJSON} {
		if bytes.Contains(raw, []byte("TESTONLY")) {
			t.Fatal("public config golden unexpectedly contains TESTONLY")
		}
	}
}
