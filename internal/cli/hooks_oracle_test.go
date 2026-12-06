package cli

import "testing"

func TestHooksMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "hooks.json") }
