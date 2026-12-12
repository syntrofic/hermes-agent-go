package cli

import "testing"

func TestPluginsToggleMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "plugins_toggle.json") }

func TestPluginsConfigMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "plugins_config.json") }

func TestPluginsInstallMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "plugins_install.json") }

func TestPluginsPackMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "plugins_pack.json") }

func TestPluginsCatalogRepinMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "plugins_catalog_repin.json")
}
func TestPluginsUpdateAllMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "plugins_update_all.json")
}
func TestPluginsCatalogLiveMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "plugins_catalog_live.json")
}

func TestPluginsCapabilitiesMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "plugins_capabilities.json")
}
func TestPluginsIdleTasksMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "plugins_idle_tasks.json")
}

func TestPluginsCheckUpdatesMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "plugins_check_updates.json")
}

func TestPluginsDoctorMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "plugins_doctor.json") }
