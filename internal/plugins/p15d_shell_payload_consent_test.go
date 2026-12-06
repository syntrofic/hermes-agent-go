package plugins

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestShellPayloadFieldsAndSerialize(t *testing.T) {
	kwargs := map[string]any{
		"tool_name": "write_file",
		"args":      map[string]any{"path": "TESTONLY-a.txt"},
		"session_id": "TESTONLY-sess",
		"turn_id":   "t1",
	}
	fields := ShellPayloadFields(kwargs, ShellPayloadOpts{
		Cwd: "/TESTONLY/cwd", Profile: "default", KanbanTaskID: nil,
	})
	if fields["tool_name"] != "write_file" {
		t.Fatalf("%v", fields)
	}
	ti, _ := fields["tool_input"].(map[string]any)
	if ti["path"] != "TESTONLY-a.txt" {
		t.Fatalf("%v", ti)
	}
	if fields["session_id"] != "TESTONLY-sess" || fields["cwd"] != "/TESTONLY/cwd" || fields["profile"] != "default" {
		t.Fatalf("%v", fields)
	}
	extra, _ := fields["extra"].(map[string]any)
	if _, ok := extra["tool_name"]; ok {
		t.Fatal("tool_name leaked into extra")
	}
	if _, ok := extra["turn_id"]; !ok {
		t.Fatal("turn_id missing from extra")
	}
	if _, ok := extra["kanban_task_id"]; !ok {
		t.Fatal("kanban_task_id missing")
	}
	// non-dict args → tool_input null
	fields = ShellPayloadFields(map[string]any{"args": "x", "parent_session_id": "p"}, ShellPayloadOpts{})
	if fields["tool_input"] != nil || fields["session_id"] != "p" {
		t.Fatalf("%v", fields)
	}
	raw, err := SerializeShellPayload("pre_tool_call", kwargs, ShellPayloadOpts{Cwd: "/TESTONLY/cwd", Profile: "default"})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["hook_event_name"] != "pre_tool_call" {
		t.Fatalf("%v", decoded)
	}
}

func TestMatchesToolAndConsentKeys(t *testing.T) {
	re, norm, warn := CompileToolMatcher(InvalidMatcherWarningKind, " write_.* ")
	if warn != "" || norm != "write_.*" || re == nil {
		t.Fatalf("norm=%q warn=%q", norm, warn)
	}
	name := "write_file"
	if !MatchesTool(norm, re, &name) {
		t.Fatal("should match")
	}
	bad := "read_file"
	if MatchesTool(norm, re, &bad) {
		t.Fatal("should not match")
	}
	if MatchesTool(norm, re, nil) {
		t.Fatal("nil tool")
	}
	if !MatchesTool("", nil, &bad) {
		t.Fatal("empty matcher matches all")
	}
	_, lit, warn := CompileToolMatcher("shell hook", "[unterminated")
	if warn == "" || !strings.Contains(warn, "is invalid") || !strings.Contains(warn, "literal equality") {
		t.Fatalf("warn=%q", warn)
	}
	name = "[unterminated"
	if !MatchesTool(lit, nil, &name) {
		t.Fatal("literal fallback")
	}

	spec := ShellHookSpec{Event: "pre_tool_call", Command: "TESTONLY-hook.sh", Matcher: "write_.*", HasMatcher: true}
	key := ShellHookRegistrationKey("/TESTONLY/home", spec)
	if key != [4]string{"/TESTONLY/home", "pre_tool_call", "write_.*", "TESTONLY-hook.sh"} {
		t.Fatalf("%v", key)
	}
	ev := "pre_tool_call"
	if !ShellHookEntryMatches(map[string]any{"event": "pre_tool_call", "command": "TESTONLY-hook.sh"}, &ev, "TESTONLY-hook.sh") {
		t.Fatal("entry match")
	}
	if !ShellHookEntryMatches(map[string]any{"event": "other", "command": "TESTONLY-hook.sh"}, nil, "TESTONLY-hook.sh") {
		t.Fatal("revoke-all command match")
	}
	if ShellHookEntryMatches("x", &ev, "TESTONLY-hook.sh") {
		t.Fatal("non-dict")
	}
	pairs := ApprovedPairs([]any{
		map[string]any{"event": "pre_tool_call", "command": "TESTONLY-hook.sh"},
		map[string]any{"event": 1, "command": "x"},
		"skip",
	})
	if !IsAllowlistedConsented(spec, pairs) {
		t.Fatal("allowlisted")
	}
	if IsAllowlistedConsented(ShellHookSpec{Event: "pre_tool_call", Command: "other"}, pairs) {
		t.Fatal("not allowlisted")
	}
	if !ResolveEffectiveAccept(nil, true, false, false) {
		t.Fatal("arg")
	}
	if !ResolveEffectiveAccept(map[string]any{"hooks_auto_accept": "YES"}, false, false, false) {
		t.Fatal("cfg str")
	}
	if ResolveEffectiveAccept(map[string]any{"hooks_auto_accept": "no"}, false, false, false) {
		t.Fatal("cfg false")
	}
	ap, readable := ParseAllowlistFixture([]byte(`{"approvals":[{"event":"pre_tool_call","command":"TESTONLY-hook.sh"}]}`))
	if !readable || len(ap) != 1 {
		t.Fatalf("%v %v", ap, readable)
	}
	ap, readable = ParseAllowlistFixture([]byte(`{"approvals":"bad"}`))
	if readable || len(ap) != 0 {
		t.Fatalf("malformed: %v %v", ap, readable)
	}
	ap, readable = ParseAllowlistFixture(nil)
	if !readable || len(ap) != 0 {
		t.Fatalf("missing: %v %v", ap, readable)
	}
}
