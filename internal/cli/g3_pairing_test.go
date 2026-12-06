package cli

import "testing"

func TestPairingMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "pairing.json") }

func TestWebhookMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "webhook.json") }
