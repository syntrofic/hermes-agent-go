package cli

import "testing"

func TestComputerUseMatchOfficial(t *testing.T) {
	old := cuaPlatform
	cuaPlatform = "darwin"
	t.Cleanup(func() { cuaPlatform = old })
	replayOracleHomeSuite(t, "computer_use_darwin.json")
}
