package cli

import (
	"strings"
	"testing"
)

func TestPluginsStatusCommandsWithEmptyHome(t *testing.T) {
	oneshotHome(t)
	for cmd, want := range map[string]string{
		"doctor":        "Plugin Doctor:",
		"check-updates": "Plugin updates",
		"idle-tasks":    "No plugin idle tasks have been seeded in this profile.",
	} {
		code, so, se := run("plugins", cmd)
		if code != 0 || !strings.Contains(so, want) || se != "" {
			t.Errorf("%s exit %d stdout=%q stderr=%q", cmd, code, so, se)
		}
	}
}
