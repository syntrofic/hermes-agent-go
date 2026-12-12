package cli

import (
	"strings"
	"testing"
)

func TestMCPRemoveMissingServer(t *testing.T) {
	oneshotHome(t)
	code, so, se := run("mcp", "remove", "TESTONLY-server")
	if code != 0 || !strings.Contains(so, "Server 'TESTONLY-server' not found in config.") || se != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
}
