package connectors

import (
	"reflect"
	"testing"
)

func TestComposePolicyConnectorAndTools(t *testing.T) {
	member := map[string]any{"mode": "allow", "connectors": []any{"gmail", "slack"}}
	body, err := ComposePolicy(member, map[string]any{"type": "connector", "connector": "slack", "enabled": false})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(body["connectors"], []string{"gmail"}) || body["scope"] != "member" {
		t.Fatalf("connector policy = %#v", body)
	}
	body, err = ComposePolicy(member, map[string]any{"type": "connector", "connector": "notion", "enabled": true})
	if err != nil || !reflect.DeepEqual(body["connectors"], []string{"gmail", "slack", "notion"}) {
		t.Fatalf("enabled connector policy = %#v, %v", body, err)
	}
	body, err = ComposePolicy(member, map[string]any{"type": "tools", "connector": "gmail", "disabled_tools": []any{"send", "delete"}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"gmail": map[string]any{"disable": []string{"send", "delete"}}}
	if !reflect.DeepEqual(body["tools"], want) {
		t.Fatalf("tool policy = %#v", body)
	}
	if _, err := ComposePolicy(member, map[string]any{"type": "tools", "connector": "slack", "disabled_tools": []any{}}); err != nil {
		t.Fatalf("enabled connector tools = %v", err)
	}
	deny := map[string]any{"mode": "deny", "disabledConnectors": []any{"slack"}}
	if _, err := ComposePolicy(deny, map[string]any{"type": "tools", "connector": "slack", "disabled_tools": []any{}}); err == nil {
		t.Fatal("disabled connector accepted a tools change")
	}
}
