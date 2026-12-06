package cli

import (
	"strings"
	"testing"
)

func TestPluginsAliasMutatorsStayExit70(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"plugins", "check"},
		{"plugins", "rm", "testonly-x"},
		{"plugins", "uninstall", "testonly-x"},
		{"plugins", "autoupdate"},
		{"plugins", "configure", "testonly-x"},
		{"plugins", "settings", "testonly-x"},
	} {
		code, so, se := run(args...)
		if code == 70 {
			if so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
				t.Fatalf("%v exit70 bad stderr=%q", args, se)
			}
			continue
		}
		if code == 2 && strings.Contains(se, "is not a `hermes plugins` command.") {
			continue
		}
		t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
	}
}
