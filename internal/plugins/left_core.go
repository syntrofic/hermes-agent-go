package plugins

// Static left-core bundled→catalog alias table (official LEFT_CORE rows that
// set plugin_key). Read-only; mirrors hermes_cli.left_core_migration.hints
// legacy_plugin_alias / legacy_plugin_keys without importing migration
// predicates or touching real homes.

type leftCoreAlias struct {
	plugin string
	key    string
	names  []string
}

// leftCoreAliases is the v0.23.6 LEFT_CORE subset that carries plugin_key.
// Deduped by (plugin, key); wecom callback shares wecom's key/names.
var leftCoreAliases = []leftCoreAlias{
	{plugin: "langfuse", key: "observability/langfuse"},
	{plugin: "google-meet", key: "google_meet"},
	{plugin: "teams-pipeline", key: "teams_pipeline"},
	{plugin: "yuanbao", key: "platforms/yuanbao", names: []string{"yuanbao-platform"}},
	{plugin: "dingtalk", key: "platforms/dingtalk", names: []string{"dingtalk-platform"}},
	{plugin: "wecom", key: "platforms/wecom", names: []string{"wecom-platform"}},
	{plugin: "weixin", key: "platforms/weixin", names: []string{"weixin-platform"}},
	{plugin: "qqbot", key: "platforms/qqbot", names: []string{"qqbot-platform"}},
	{plugin: "feishu", key: "platforms/feishu", names: []string{"feishu-platform"}},
}

// LegacyPluginAlias is official legacy_plugin_alias: catalog plugin for a
// bundled key/name that left core, else "".
func LegacyPluginAlias(name string) string {
	if name == "" {
		return ""
	}
	for _, f := range leftCoreAliases {
		if name == f.key {
			return f.plugin
		}
		for _, n := range f.names {
			if name == n {
				return f.plugin
			}
		}
	}
	return ""
}

// LegacyPluginKeys is official legacy_plugin_keys: bundled keys that now name
// catalog plugin (inverse of LegacyPluginAlias).
func LegacyPluginKeys(plugin string) []string {
	if plugin == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, f := range leftCoreAliases {
		if f.plugin != plugin || f.key == "" {
			continue
		}
		add := func(s string) {
			if s == "" || seen[s] {
				return
			}
			seen[s] = true
			out = append(out, s)
		}
		add(f.key)
		for _, n := range f.names {
			add(n)
		}
	}
	return out
}
