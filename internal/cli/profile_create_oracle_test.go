package cli

import "testing"

func TestProfileCreateMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "profile_create.json")
}
