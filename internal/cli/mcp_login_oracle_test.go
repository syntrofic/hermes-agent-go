package cli

import "testing"

func TestMcpLoginMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "mcp_login.json") }
