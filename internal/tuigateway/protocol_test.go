package tuigateway

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func serveLines(t *testing.T, epoch string, reqs string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := ServeWithEpoch(strings.NewReader(reqs), &out, epoch); err != nil {
		t.Fatal(err)
	}
	return decodeLines(t, out.String())
}

func decodeLines(t *testing.T, raw string) []map[string]any {
	t.Helper()
	raw = strings.TrimSuffix(raw, "\n")
	if raw == "" {
		return nil
	}
	var frames []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		frames = append(frames, m)
	}
	return frames
}

func TestReadyThenPing(t *testing.T) {
	const epoch = "0123456789abcdef0123456789abcdef"
	frames := serveLines(t, epoch, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{}}`+"\n")
	if len(frames) != 2 {
		t.Fatalf("want ready+pong, got %d %#v", len(frames), frames)
	}
	ready := frames[0]
	if ready["jsonrpc"] != "2.0" || ready["method"] != "event" {
		t.Fatalf("ready envelope %#v", ready)
	}
	params := ready["params"].(map[string]any)
	if params["type"] != "gateway.ready" {
		t.Fatalf("type %#v", params["type"])
	}
	payload := params["payload"].(map[string]any)
	if payload["change_events"] != true || payload["replay_epoch"] != epoch {
		t.Fatalf("payload %#v", payload)
	}
	skin, ok := payload["skin"].(map[string]any)
	if !ok {
		t.Fatalf("skin %#v", payload["skin"])
	}
	assertOfficialDefaultSkin(t, skin)
	if _, ok := payload["heartbeat"]; ok {
		t.Fatalf("stdio ready must omit heartbeat: %#v", payload)
	}
	if _, ok := payload["session_authority"]; ok {
		t.Fatalf("stdio ready must omit session_authority: %#v", payload)
	}
	pong := frames[1]
	if pong["id"].(float64) != 1 {
		t.Fatalf("id %#v", pong["id"])
	}
	if pong["result"].(map[string]any)["pong"] != true {
		t.Fatalf("pong %#v", pong)
	}
}

func TestGatewayCapabilities(t *testing.T) {
	frames := serveLines(t, "e", `{"jsonrpc":"2.0","id":"cap","method":"gateway.capabilities","params":{}}`+"\n")
	if len(frames) != 2 {
		t.Fatalf("frames %d", len(frames))
	}
	res := frames[1]["result"].(map[string]any)
	if res["per_session_exclusive_submit"] != true {
		t.Fatalf("capabilities %#v", res)
	}
}

func TestClientCapabilitiesStdio(t *testing.T) {
	req := `{"jsonrpc":"2.0","id":2,"method":"client.capabilities","params":{"server_requests":true}}` + "\n"
	frames := serveLines(t, "e", req)
	res := frames[1]["result"].(map[string]any)
	if res["declines_not_shown"] != true || res["canonical_clarify_batch"] != true {
		t.Fatalf("flags %#v", res)
	}
	if res["client_activity"] != false {
		t.Fatalf("stdio client_activity must be false, got %#v", res["client_activity"])
	}
	got, _ := res["server_requests"].([]any)
	if len(got) != len(ServerRequests) {
		t.Fatalf("server_requests len %d want %d", len(got), len(ServerRequests))
	}
	for i, name := range ServerRequests {
		if got[i] != name {
			t.Fatalf("server_requests[%d]=%v want %s", i, got[i], name)
		}
	}
}

func TestUnknownMethodTypography(t *testing.T) {
	frames := serveLines(t, "e", `{"jsonrpc":"2.0","id":"1","method":"no.such.method","params":{}}`+"\n")
	errObj := frames[1]["error"].(map[string]any)
	if errObj["code"].(float64) != -32601 {
		t.Fatalf("code %#v", errObj)
	}
	want := "unknown method: no.such.method — not available on this Hermes backend"
	if errObj["message"] != want {
		t.Fatalf("message %q", errObj["message"])
	}
}

func TestPromptSubmitStaysUnknown(t *testing.T) {
	req := `{"jsonrpc":"2.0","id":3,"method":"prompt.submit","params":{"session_id":"s","text":"hi"}}` + "\n"
	frames := serveLines(t, "e", req)
	errObj := frames[1]["error"].(map[string]any)
	if errObj["code"].(float64) != -32601 {
		t.Fatalf("code %#v", errObj)
	}
	if !strings.HasPrefix(errObj["message"].(string), "unknown method: prompt.submit") {
		t.Fatalf("message %q", errObj["message"])
	}
}

func TestParseError(t *testing.T) {
	frames := serveLines(t, "e", "{not-json\n")
	errObj := frames[1]["error"].(map[string]any)
	if errObj["code"].(float64) != -32700 || errObj["message"] != "parse error" {
		t.Fatalf("parse error %#v", errObj)
	}
	if frames[1]["id"] != nil {
		t.Fatalf("id must be null, got %#v", frames[1]["id"])
	}
}

func TestInvalidRequestAndParams(t *testing.T) {
	frames := serveLines(t, "e",
		"[]\n"+
			`{"jsonrpc":"2.0","id":1,"params":{}}`+"\n"+
			`{"jsonrpc":"2.0","id":2,"method":"ping","params":[]}`+"\n")
	if len(frames) != 4 { // ready + 3 errors
		t.Fatalf("got %d frames", len(frames))
	}
	if frames[1]["error"].(map[string]any)["code"].(float64) != -32600 {
		t.Fatalf("array: %#v", frames[1])
	}
	if frames[2]["error"].(map[string]any)["message"] != "invalid request: method must be a non-empty string" {
		t.Fatalf("missing method: %#v", frames[2])
	}
	if frames[3]["error"].(map[string]any)["code"].(float64) != -32602 {
		t.Fatalf("bad params: %#v", frames[3])
	}
}

func TestUnknownKeyIs4000(t *testing.T) {
	frames := serveLines(t, "e", `{"jsonrpc":"2.0","id":2,"method":"ping","params":{"unexpected":true}}`+"\n")
	errObj := frames[1]["error"].(map[string]any)
	if errObj["code"].(float64) != 4000 {
		t.Fatalf("code %#v", errObj)
	}
	msg := errObj["message"].(string)
	if !strings.HasPrefix(msg, "invalid params for ping: unexpected: Extra inputs are not permitted") {
		t.Fatalf("message %q", msg)
	}
	if !strings.Contains(msg, "run `hermes update` and restart both") {
		t.Fatalf("missing update typography: %q", msg)
	}
}

func TestResponseFrameIsDropped(t *testing.T) {
	frames := serveLines(t, "e", `{"jsonrpc":"2.0","id":"srq-abc","result":{"value":"yes"}}`+"\n")
	if len(frames) != 1 {
		t.Fatalf("response frames must not be answered, got %#v", frames)
	}
}

func TestServeStopsOnEOF(t *testing.T) {
	pr, pw := io.Pipe()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- ServeWithEpoch(pr, &out, "deadbeefdeadbeefdeadbeefdeadbeef") }()
	// Close the client stdin; the server must return and not leave a goroutine.
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after stdin EOF")
	}
	frames := decodeLines(t, out.String())
	if len(frames) != 1 || frames[0]["params"].(map[string]any)["type"] != "gateway.ready" {
		t.Fatalf("want only ready, got %#v", frames)
	}
}

func TestReplayEpochIsOpaqueHex(t *testing.T) {
	a, b := NewReplayEpoch(), NewReplayEpoch()
	if len(a) != 32 || len(b) != 32 || a == b {
		t.Fatalf("epochs %q %q", a, b)
	}
	for _, c := range a {
		if c < '0' || (c > '9' && c < 'a') || c > 'f' {
			t.Fatalf("non-hex epoch %q", a)
		}
	}
}

func TestDefaultSkinTypography(t *testing.T) {
	assertOfficialDefaultSkin(t, SkinMap(DefaultSkin()))
}

func TestOfficialDefaultToolEmojisTypography(t *testing.T) {
	skin := DefaultSkin()
	if skin.ToolEmojis == nil || len(skin.ToolEmojis) != 0 {
		t.Fatalf("official default tool_emojis typography must be empty, got %#v", skin.ToolEmojis)
	}
	raw, err := json.Marshal(skin)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	assertOfficialDefaultSkin(t, got)

	// Official skin_payload except path: a broken payload fails soft to empty
	// nested objects, never a partial invented palette or invented emoji keys.
	broken := skinFromJSON([]byte("not-json"))
	if broken.Name != "" || broken.ToolPrefix != "" || broken.HelpHeader != "" {
		t.Fatalf("broken payload typography leaked default fields: %#v", broken)
	}
	if len(broken.Colors) != 0 || len(broken.LightColors) != 0 || len(broken.DarkColors) != 0 ||
		len(broken.Branding) != 0 || len(broken.ToolEmojis) != 0 {
		t.Fatalf("broken payload typography invented map entries: %#v", broken)
	}
}

func assertOfficialDefaultSkin(t *testing.T, got map[string]any) {
	t.Helper()
	var want map[string]any
	if err := json.Unmarshal(officialDefaultSkinJSON, &want); err != nil {
		t.Fatal(err)
	}
	// Official Python skin_payload() omits tool_emojis; official SkinConfig
	// default typography is an empty string-to-string object. Other official
	// snapshot fields must stay byte-comparable.
	want["tool_emojis"] = map[string]any{}
	if !jsonEqual(want, got) {
		t.Fatalf("default skin typography mismatch\nwant %#v\n got %#v", want, got)
	}
	emojis, ok := got["tool_emojis"].(map[string]any)
	if !ok || len(emojis) != 0 {
		t.Fatalf("official default tool_emojis typography must be {}: %#v", got["tool_emojis"])
	}
	// spinner and description stay engine-internal and off the wire.
	for _, banned := range []string{"spinner", "description"} {
		if _, ok := got[banned]; ok {
			t.Fatalf("unofficial key %q: %#v", banned, got)
		}
	}
	if got["name"] != "default" {
		t.Fatalf("name %v", got["name"])
	}
	if got["tool_prefix"] != "┊" {
		t.Fatalf("tool_prefix %v", got["tool_prefix"])
	}
	if got["help_header"] != "(^_^)? Available Commands" {
		t.Fatalf("help_header %v", got["help_header"])
	}
	if got["customCSS"] != "" || got["banner_logo"] != "" || got["banner_hero"] != "" {
		t.Fatalf("empty typography %#v", got)
	}
	dark, ok := got["dark_colors"].(map[string]any)
	if !ok || len(dark) != 0 {
		t.Fatalf("dark_colors must be {}: %#v", got["dark_colors"])
	}
	colors := got["colors"].(map[string]any)
	if colors["banner_title"] != "#FFD700" || colors["banner_border"] != "#CD7F32" || colors["ui_ok"] != "#4caf50" {
		t.Fatalf("colors typography %#v", colors)
	}
	light := got["light_colors"].(map[string]any)
	if light["banner_title"] != "#C8961E" || light["status_bar_bg"] != "#F5F5F5" {
		t.Fatalf("light_colors typography %#v", light)
	}
	brand := got["branding"].(map[string]any)
	if brand["agent_name"] != "Hermes Agent" || brand["prompt_symbol"] != "❯" || brand["help_header"] != "(^_^)? Available Commands" {
		t.Fatalf("branding typography %#v", brand)
	}
}

func jsonEqual(a, b any) bool {
	ab, err := json.Marshal(a)
	if err != nil {
		return false
	}
	bb, err := json.Marshal(b)
	if err != nil {
		return false
	}
	var ax, bx any
	if json.Unmarshal(ab, &ax) != nil || json.Unmarshal(bb, &bx) != nil {
		return false
	}
	return jsonValueEqual(ax, bx)
}

func jsonValueEqual(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, v := range av {
			if !jsonValueEqual(v, bv[k]) {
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
			if !jsonValueEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}
