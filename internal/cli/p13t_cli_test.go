package cli

import (
	"strings"
	"testing"
)

func TestPluginsDoctorRemoveConfigPackExit70(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"plugins", "doctor"},
		{"plugins", "remove", "testonly-x"},
		{"plugins", "config", "testonly-x"},
		{"plugins", "pack", "show", "TESTONLY-pack.yaml"},
		{"plugins", "check-updates"},
		{"plugins", "auto-update"},
		{"plugins", "idle-tasks"},
	} {
		code, so, se := run(args...)
		if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
			t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
}

func TestPluginsTrustUpdateURLExit70(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("plugins", "trust-update-url", "testonly-x")
	if code != 70 || so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
}
