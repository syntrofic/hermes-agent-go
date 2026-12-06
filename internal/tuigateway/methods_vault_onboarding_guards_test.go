package tuigateway

import "testing"

func TestOracleTUIVaultOnboardingGuards(t *testing.T) {
	replayOracleTUISuite(t, "tui_vault_onboarding_guards", nil)
}
