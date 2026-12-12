package cli

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/slash"
)

func TestInsightsCLIMatchesSlash(t *testing.T) {
	fixtureHome(t)
	code, so, se := run("insights", "--days", "90000", "--source", "telegram")
	if code != 0 || se != "" || !strings.Contains(so, "Last 90000 days (telegram)") || !strings.Contains(so, "Most messages        1 msgs             (Feb 01, sess-beta)") {
		t.Fatalf("code=%d err=%q stdout=%q", code, se, so)
	}
	env := &slash.Env{}
	fillSlashSessions(env)
	for _, query := range []string{"/insights 90000 --source telegram", "/insights --source telegram --days 90000"} {
		if got := slash.Dispatch(query, env); got.Output != so {
			t.Errorf("slash %s differs:\n%s\nwant\n%s", query, got.Output, so)
		}
	}
	if code, so, se = run("insights", "--days", "0"); code != 0 || se != "" || so != "  No sessions found in the last 0 days.\n" {
		t.Fatalf("zero days: %d %q %q", code, so, se)
	}
}
