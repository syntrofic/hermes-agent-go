package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestSetModePersistsAndFallsBack(t *testing.T) {
	p10cHome(t)
	s := &stdioServer{}
	frames := serveOn(t, s, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"."}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)
	frames = serveOn(t, s,
		`{"jsonrpc":"2.0","id":2,"method":"session/set_mode","params":{"sessionId":`+mustJSON(t, sid)+`,"modeId":"accept_edits"}}`+"\n"+
			`{"jsonrpc":"2.0","id":3,"method":"session/load","params":{"sessionId":`+mustJSON(t, sid)+`,"cwd":"."}}`+"\n"+
			`{"jsonrpc":"2.0","id":4,"method":"session/set_mode","params":{"sessionId":`+mustJSON(t, sid)+`,"modeId":"not-a-mode"}}`+"\n"+
			`{"jsonrpc":"2.0","id":5,"method":"session/load","params":{"sessionId":`+mustJSON(t, sid)+`,"cwd":"."}}`+"\n")
	if len(frames) != 4 {
		t.Fatalf("frames %d %#v", len(frames), frames)
	}
	res2 := frames[0]["result"].(map[string]any)
	if len(res2) != 0 {
		t.Fatalf("set_mode success typography %#v", frames[0])
	}
	modes := frames[1]["result"].(map[string]any)["modes"].(map[string]any)
	if modes["currentModeId"] != "accept_edits" {
		t.Fatalf("after accept_edits %#v", modes)
	}
	if len(frames[2]["result"].(map[string]any)) != 0 {
		t.Fatalf("unknown mode is still {} %#v", frames[2])
	}
	modes = frames[3]["result"].(map[string]any)["modes"].(map[string]any)
	if modes["currentModeId"] != "default" {
		t.Fatalf("unknown mode must fall back to default %#v", modes)
	}
}

func TestSetModeMissingSessionIsEmptySuccess(t *testing.T) {
	p10cHome(t)
	frames := rpcFrames(t, `{"jsonrpc":"2.0","id":1,"method":"session/set_mode","params":{"sessionId":"missing","modeId":"default"}}`+"\n")
	if _, ok := frames[0]["error"]; ok {
		t.Fatalf("missing session is official None -> {}: %#v", frames[0])
	}
	if len(frames[0]["result"].(map[string]any)) != 0 {
		t.Fatalf("result %#v", frames[0])
	}
}

func TestSetModeMissingParamsTypography(t *testing.T) {
	p10cHome(t)
	frames := rpcFrames(t, `{"jsonrpc":"2.0","id":1,"method":"session/set_mode","params":{}}`+"\n")
	errObj := frames[0]["error"].(map[string]any)
	if errObj["code"].(float64) != -32602 {
		t.Fatalf("code %#v", errObj)
	}
	errs := errObj["data"].(map[string]any)["errors"].([]any)
	if len(errs) != 2 {
		t.Fatalf("errors %#v", errs)
	}
	if errs[0].(map[string]any)["loc"].([]any)[0] != "modeId" || errs[1].(map[string]any)["loc"].([]any)[0] != "sessionId" {
		t.Fatalf("field order %#v", errs)
	}
}

func TestSetModelConfiguredAndRejectsUnknown(t *testing.T) {
	home := p10cHome(t)
	writeOpenRouterFixture(t, home)
	// Keep this case offline: live catalog is covered by httpxtest in model_catalog_test.go.
	prev := fetchProviderModels
	fetchProviderModels = func(ctx context.Context, baseURL, apiKey string, headers map[string]string) []string {
		return nil
	}
	t.Cleanup(func() { fetchProviderModels = prev })
	s := &stdioServer{}
	frames := serveOn(t, s, `{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":"."}}`+"\n")
	sid := frames[0]["result"].(map[string]any)["sessionId"].(string)
	frames = serveOn(t, s,
		`{"jsonrpc":"2.0","id":2,"method":"session/set_model","params":{"sessionId":`+mustJSON(t, sid)+`,"modelId":"fixture-or-model"}}`+"\n"+
			`{"jsonrpc":"2.0","id":3,"method":"session/set_model","params":{"sessionId":`+mustJSON(t, sid)+`,"modelId":"not-a-real-model-xyz"}}`+"\n"+
			`{"jsonrpc":"2.0","id":4,"method":"session/set_model","params":{"sessionId":`+mustJSON(t, sid)+`,"modelId":""}}`+"\n")
	if _, hasErr := frames[0]["error"]; hasErr {
		t.Fatalf("configured model must succeed: %#v", frames[0])
	}
	if res, _ := frames[0]["result"].(map[string]any); len(res) != 0 {
		t.Fatalf("configured model must succeed: %#v", frames[0])
	}
	errObj, _ := frames[1]["error"].(map[string]any)
	if errObj == nil {
		t.Fatalf("unknown model must be -32602, got %#v", frames[1])
	}
	if errObj["code"].(float64) != -32602 || errObj["message"] != "Invalid params" {
		t.Fatalf("reject typography %#v", errObj)
	}
	details, _ := errObj["data"].(map[string]any)["details"].(string)
	if details != "Model `not-a-real-model-xyz` was not found in this provider's model listing." {
		t.Fatalf("details %q", details)
	}
	errObj = frames[2]["error"].(map[string]any)
	if errObj["data"].(map[string]any)["details"] != "Model name cannot be empty." {
		t.Fatalf("empty typography %#v", errObj)
	}
}

func TestSetModelBusyAndMissingSession(t *testing.T) {
	p10cHome(t)
	var mem memory
	created := mem.newSession(".")
	mem.mu.Lock()
	s := mem.sessions[created.SessionID]
	s.Running = true
	mem.sessions[created.SessionID] = s
	mem.mu.Unlock()
	if err := mem.setModel(created.SessionID, "fixture-or-model"); err == nil || err.Code != -32603 || err.Message != SessionBusyMessage || err.Data != nil {
		t.Fatalf("busy %#v", err)
	}
	if err := mem.setModel("missing", "fixture-or-model"); err != nil {
		t.Fatalf("missing session is official None, got %#v", err)
	}
}

func TestCancelNotificationHasNoResponse(t *testing.T) {
	p10cHome(t)
	var mem memory
	created := mem.newSession(".")
	mem.mu.Lock()
	s := mem.sessions[created.SessionID]
	s.Running = true
	s.CurrentPrompt = "do the work"
	mem.sessions[created.SessionID] = s
	mem.mu.Unlock()

	note := `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":` + mustJSON(t, created.SessionID) + `}}` + "\n"
	// Drive the same memory by serving initialize only is a new server;
	// use handleCancelNotification through Serve on a fresh server would
	// not see this memory. Call cancel on this memory, then also check
	// a standalone Serve writes no frame for the notification.
	mem.cancel(created.SessionID)
	got, ok := mem.getOrRestore(created.SessionID)
	if !ok || !got.CancelRequested || got.InterruptedPrompt != "do the work" {
		t.Fatalf("cancel state %+v ok=%v", got, ok)
	}
	frames := rpcFrames(t, note)
	if len(frames) != 0 {
		t.Fatalf("notification must have no response, got %#v", frames)
	}
}

func TestCancelWithRequestIdIsMethodNotFound(t *testing.T) {
	p10cHome(t)
	frames := rpcFrames(t, `{"jsonrpc":"2.0","id":1,"method":"session/cancel","params":{"sessionId":"x"}}`+"\n")
	errObj := frames[0]["error"].(map[string]any)
	if errObj["code"].(float64) != -32601 || errObj["message"] != "Method not found" {
		t.Fatalf("error %#v", errObj)
	}
	if errObj["data"].(map[string]any)["method"] != "session/cancel" {
		t.Fatalf("data %#v", errObj["data"])
	}
}

func TestSessionPromptStillMethodNotFound(t *testing.T) {
	p10cHome(t)
	frames := rpcFrames(t, `{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"x","prompt":[]}}`+"\n")
	errObj := frames[0]["error"].(map[string]any)
	if errObj["code"].(float64) != -32601 {
		t.Fatalf("prompt still leftover %#v", errObj)
	}
}

func TestSetModeResultJSONHasEmptyObject(t *testing.T) {
	p10cHome(t)
	var out strings.Builder
	req := `{"jsonrpc":"2.0","id":1,"method":"session/set_mode","params":{"sessionId":"missing","modeId":"default"}}` + "\n"
	if err := Serve(strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"result":{}`) {
		t.Fatalf("result object must be present: %q", out.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["result"]) != "{}" {
		t.Fatalf("result raw %s", raw["result"])
	}
}
