package observability

import "testing"

func TestConsentState(t *testing.T) {
	empty := ConsentState(nil)
	if empty.Enabled || empty.Send || empty.Decided || empty.Reask {
		t.Fatalf("empty: %+v", empty)
	}
	yes := ConsentState(map[string]any{"telemetry": map[string]any{"shared_metrics": map[string]any{
		"enabled": true, "send": true, "offer_version": 2,
	}}})
	if !yes.Enabled || !yes.Send || !yes.Decided || yes.Reask {
		t.Fatalf("yes: %+v", yes)
	}
	reask := ConsentState(map[string]any{"telemetry": map[string]any{"shared_metrics": map[string]any{
		"enabled": false, "send": false,
	}}})
	if reask.Enabled || reask.Send || reask.Decided || !reask.Reask {
		t.Fatalf("reask: %+v", reask)
	}
}
