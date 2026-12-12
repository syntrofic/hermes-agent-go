package cli

import "testing"

func TestMigrateMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "migrate.json")
}
