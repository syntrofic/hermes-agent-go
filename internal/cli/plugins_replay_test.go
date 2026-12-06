package cli

import "testing"

func TestPluginsToggleMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "plugins_toggle.json") }

func TestPluginsConfigMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "plugins_config.json") }

func TestPluginsInstallMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "plugins_install.json") }

func TestPluginsCheckUpdatesMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "plugins_check_updates.json") }
