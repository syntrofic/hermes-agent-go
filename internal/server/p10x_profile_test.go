package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

const fixtureProfileName = "testonly-alt"

func TestProfileQueryTypography(t *testing.T) {
	srv := startLoopback(t)
	base := "http://" + srv.Addr()
	hdr := tokenHeader()

	// Official empty/current stay on the process home even with no store (503).
	for _, q := range []string{"", "?profile=", "?profile=current", "?profile=CURRENT"} {
		code, body := get(t, base+"/api/sessions"+q, hdr)
		if code != http.StatusServiceUnavailable {
			t.Fatalf("current alias typography %q: %d", q, code)
		}
		var errBody map[string]any
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Fatal(err)
		}
		if errBody["detail"] != store.SessionStoreUninitialized {
			t.Fatal("current alias must keep process-home 503 typography")
		}
	}

	code, body := get(t, base+"/api/sessions?profile=nope", hdr)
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

	code, body = get(t, base+"/api/sessions?profile=Bad%20Name", hdr)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid typography %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	// Official sessions typography normalizes first, then validates the canon.
	wantInvalid := officialInvalidProfileName("bad name")
	if errBody["detail"] != wantInvalid {
		t.Fatal("invalid profile typography")
	}

	code, body = get(t, base+"/api/sessions?profile=tmp", hdr)
	if code != http.StatusBadRequest {
		t.Fatalf("reserved typography %d", code)
	}
	if err := json.Unmarshal(body, &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["detail"] != officialValidateProfileName("tmp") {
		t.Fatal("reserved profile typography")
	}

	// Official config validates as given: mixed-case default is 400, not a resolve.
	code, body = get(t, base+"/api/config?profile=Default", hdr)
	if code != http.StatusBadRequest {
		t.Fatalf("config mixed-case typography %d", code)
	}

	// Official search returns empty results for a blank q without resolving profile.
	code, body = get(t, base+"/api/sessions/search?profile=nope", hdr)
	if code != 200 {
		t.Fatalf("empty search typography %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	results, _ := page.(*pyval.Map).Get("results")
	arr, _ := results.([]any)
	if len(arr) != 0 {
		t.Fatal("empty search must stay {results:[]}")
	}

	// Unknown names must not create a profile directory under the fixture root.
	ghost := filepath.Join(home.Dir(), "profiles", "nope")
	if _, err := os.Lstat(ghost); !os.IsNotExist(err) {
		t.Fatal("unknown profile must not create a directory")
	}
}

func TestOtherProfileReadOnlyTypography(t *testing.T) {
	srv := startLoopback(t)
	processHome := home.Dir()
	altHome := seedFixtureProfile(t, fixtureProfileName)

	processDB, err := store.Open(store.DefaultPath(processHome))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := processDB.CreateSession(store.Session{ID: "sess-main", Source: "cli", StartedAt: 10, Title: "process alpha"}); err != nil {
		t.Fatal(err)
	}
	if _, err := processDB.AppendMessage(store.Message{SessionID: "sess-main", Role: "user", Content: "process alpha ask", Timestamp: 11}); err != nil {
		t.Fatal(err)
	}
	if err := processDB.Close(); err != nil {
		t.Fatal(err)
	}

	altDB, err := store.Open(store.DefaultPath(altHome))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := altDB.CreateSession(store.Session{ID: "sess-alt", Source: "cli", StartedAt: 20, Title: "alt beta"}); err != nil {
		t.Fatal(err)
	}
	if _, err := altDB.AppendMessage(store.Message{SessionID: "sess-alt", Role: "user", Content: "alt beta ask", Timestamp: 21}); err != nil {
		t.Fatal(err)
	}
	if _, err := altDB.AppendMessage(store.Message{SessionID: "sess-alt", Role: "assistant", Content: "alt beta answer", Timestamp: 22}); err != nil {
		t.Fatal(err)
	}
	if err := altDB.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(processHome, "config.yaml"), []byte("model:\n  default: testonly-process-model\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(altHome, "config.yaml"), []byte("model:\n  default: testonly-alt-model\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	q := "profile=" + fixtureProfileName

	// Current / default stay on the process home.
	for _, path := range []string{"/api/sessions", "/api/sessions?profile=current", "/api/sessions?profile=default"} {
		code, body := get(t, base+path, hdr)
		if code != 200 {
			t.Fatalf("%s typography %d", path, code)
		}
		ids := sessionIDs(t, body)
		if !strEq(ids, []string{"sess-main"}) {
			t.Fatalf("process catalog typography %s %v", path, ids)
		}
		row := firstSession(t, body)
		if v, _ := row.Get("profile"); v != "default" {
			t.Fatal("process profile stamp typography")
		}
		if v, _ := row.Get("is_default_profile"); v != true {
			t.Fatal("process is_default_profile typography")
		}
	}

	code, body := get(t, base+"/api/sessions?"+q, hdr)
	if code != 200 {
		t.Fatalf("other list typography %d", code)
	}
	ids := sessionIDs(t, body)
	if !strEq(ids, []string{"sess-alt"}) {
		t.Fatalf("other catalog typography %v", ids)
	}
	row := firstSession(t, body)
	if v, _ := row.Get("profile"); v != fixtureProfileName {
		t.Fatal("other profile stamp typography")
	}
	if v, _ := row.Get("is_default_profile"); v != false {
		t.Fatal("other is_default_profile typography")
	}

	code, body = get(t, base+"/api/sessions/sess-alt?"+q, hdr)
	if code != 200 {
		t.Fatalf("other detail typography %d", code)
	}
	detail, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	dm := detail.(*pyval.Map)
	if v, _ := dm.Get("id"); v != "sess-alt" {
		t.Fatal("other detail id typography")
	}
	if v, _ := dm.Get("profile"); v != fixtureProfileName {
		t.Fatal("other detail profile typography")
	}
	if v, _ := dm.Get("is_default_profile"); v != false {
		t.Fatal("other detail is_default_profile typography")
	}

	code, _ = get(t, base+"/api/sessions/sess-alt", hdr)
	if code != http.StatusNotFound {
		t.Fatalf("process must not see the other profile session: %d", code)
	}
	code, _ = get(t, base+"/api/sessions/sess-main?"+q, hdr)
	if code != http.StatusNotFound {
		t.Fatalf("other profile must not see the process session: %d", code)
	}

	code, body = get(t, base+"/api/sessions/search?q=beta&"+q, hdr)
	if code != 200 {
		t.Fatalf("other search typography %d", code)
	}
	searchIDs := searchSessionIDs(t, body)
	if !strEq(searchIDs, []string{"sess-alt"}) {
		t.Fatalf("other search typography %v", searchIDs)
	}
	code, body = get(t, base+"/api/sessions/search?q=alpha", hdr)
	if code != 200 {
		t.Fatalf("process search typography %d", code)
	}
	if !strEq(searchSessionIDs(t, body), []string{"sess-main"}) {
		t.Fatal("process search typography")
	}

	code, body = get(t, base+"/api/sessions/stats?"+q, hdr)
	if code != 200 {
		t.Fatalf("other stats typography %d", code)
	}
	stats, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := stats.(*pyval.Map).Get("total"); v != int64(1) {
		t.Fatal("other stats count typography")
	}
	if v, _ := stats.(*pyval.Map).Get("messages"); v != int64(2) {
		t.Fatal("other stats message typography")
	}

	code, body = get(t, base+"/api/sessions/sess-alt/messages?limit=10&order=oldest&"+q, hdr)
	if code != 200 {
		t.Fatalf("other messages typography %d", code)
	}
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	pm := page.(*pyval.Map)
	if v, _ := pm.Get("profile"); v != fixtureProfileName {
		t.Fatal("other messages profile typography")
	}
	if !strEq(messageContents(pm), []string{"alt beta ask", "alt beta answer"}) {
		t.Fatal("other messages content typography")
	}

	code, body = get(t, base+"/api/sessions/sess-alt/timeline?"+q, hdr)
	if code != 200 {
		t.Fatalf("other timeline typography %d", code)
	}
	tl, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	if !strEq(timelinePreviews(tl.(*pyval.Map)), []string{"alt beta ask"}) {
		t.Fatal("other timeline typography")
	}
	entries, _ := tl.(*pyval.Map).Get("entries")
	rowID, _ := entries.([]any)[0].(*pyval.Map).Get("row_id")

	code, body = get(t, base+"/api/sessions/sess-alt/messages/around?row_id="+jsonNumber(rowID)+"&limit=10&"+q, hdr)
	if code != 200 {
		t.Fatalf("other around typography %d", code)
	}
	around, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	am := around.(*pyval.Map)
	if v, _ := am.Get("profile"); v != fixtureProfileName {
		t.Fatal("other around profile typography")
	}
	if !strEq(messageContents(am), []string{"alt beta ask", "alt beta answer"}) {
		t.Fatal("other around content typography")
	}

	code, body = get(t, base+"/api/config?"+q, hdr)
	if code != 200 {
		t.Fatalf("other config typography %d", code)
	}
	if configDefault(t, body) != "testonly-alt-model" {
		t.Fatal("other config typography")
	}
	code, body = get(t, base+"/api/config", hdr)
	if code != 200 {
		t.Fatalf("process config typography %d", code)
	}
	if configDefault(t, body) != "testonly-process-model" {
		t.Fatal("process config typography")
	}
	code, body = get(t, base+"/api/config?profile=current", hdr)
	if code != 200 {
		t.Fatalf("config current typography %d", code)
	}
	if configDefault(t, body) != "testonly-process-model" {
		t.Fatal("config current typography")
	}

	// Existing public and token-gated routes stay intact.
	for _, path := range []string{"/api/health", "/api/status", "/api/config/defaults", "/api/config/schema"} {
		code, _ = get(t, base+path, nil)
		if code != 200 {
			t.Fatalf("%s typography %d", path, code)
		}
	}
}

func TestOtherProfileMissingStoreIs503(t *testing.T) {
	srv := startLoopback(t)
	altHome := seedFixtureProfile(t, fixtureProfileName)
	if err := os.WriteFile(filepath.Join(altHome, "config.yaml"), []byte("model:\n  default: testonly-empty-model\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if store.Exists(store.DefaultPath(altHome)) {
		t.Fatal("fixture must not pre-create state.db")
	}

	base := "http://" + srv.Addr()
	hdr := tokenHeader()
	q := "profile=" + fixtureProfileName
	for _, path := range []string{
		"/api/sessions?" + q,
		"/api/sessions/missing?" + q,
		"/api/sessions/stats?" + q,
		"/api/sessions/search?q=beta&" + q,
		"/api/sessions/missing/messages?" + q,
		"/api/sessions/missing/timeline?" + q,
		"/api/sessions/missing/messages/around?row_id=1&" + q,
	} {
		code, body := get(t, base+path, hdr)
		if code != http.StatusServiceUnavailable {
			t.Fatalf("%s typography %d", path, code)
		}
		var errBody map[string]any
		if err := json.Unmarshal(body, &errBody); err != nil {
			t.Fatal(err)
		}
		if errBody["detail"] != store.SessionStoreUninitialized {
			t.Fatal("other-profile 503 typography")
		}
	}
	if store.Exists(store.DefaultPath(altHome)) {
		t.Fatal("GET must not create the other profile state.db")
	}
	if store.Exists(store.DefaultPath(home.Dir())) {
		t.Fatal("GET must not create the process state.db")
	}

	code, body := get(t, base+"/api/config?"+q, hdr)
	if code != 200 {
		t.Fatalf("config without state.db typography %d", code)
	}
	if configDefault(t, body) != "testonly-empty-model" {
		t.Fatal("other config typography without a session store")
	}
}

func seedFixtureProfile(t *testing.T, name string) string {
	t.Helper()
	if officialValidateProfileName(name) != "" {
		t.Fatal("fixture profile name typography")
	}
	root := home.Dir()
	dir := filepath.Join(root, "profiles", name)
	if !withinRoot(root, dir) {
		t.Fatal("fixture path escaped the process home")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func sessionIDs(t *testing.T, body []byte) []string {
	t.Helper()
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := page.(*pyval.Map).Get("sessions")
	arr, _ := raw.([]any)
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		id, _ := item.(*pyval.Map).Get("id")
		s, _ := id.(string)
		out = append(out, s)
	}
	return out
}

func firstSession(t *testing.T, body []byte) *pyval.Map {
	t.Helper()
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := page.(*pyval.Map).Get("sessions")
	arr, _ := raw.([]any)
	if len(arr) == 0 {
		t.Fatal("missing session row")
	}
	return arr[0].(*pyval.Map)
}

func searchSessionIDs(t *testing.T, body []byte) []string {
	t.Helper()
	page, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := page.(*pyval.Map).Get("results")
	arr, _ := raw.([]any)
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		id, _ := item.(*pyval.Map).Get("session_id")
		s, _ := id.(string)
		out = append(out, s)
	}
	return out
}

func configDefault(t *testing.T, body []byte) string {
	t.Helper()
	cfg, err := pyval.FromJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := cfg.(*pyval.Map).Get("model")
	if !ok {
		t.Fatal("missing model")
	}
	s, _ := v.(string)
	return s
}
