package cli

import "testing"

func TestPortalMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "portal.json")
}
