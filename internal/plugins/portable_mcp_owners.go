package plugins

// PortableMCPOwners returns enabled plugins' declared server names without
// loading their code. Explicitly configured servers take precedence.
func PortableMCPOwners(dir string) map[string]string {
	out := map[string]string{}
	sel, err := ReadSelection(dir)
	if err != nil {
		return out
	}
	for _, e := range DiscoverAll(dir) {
		if e.Source == "entrypoint" || !isPortablePluginDir(e.Dir) || Status(e, sel.Enabled, sel.Disabled, nil, UserPluginsDir(dir)) != "enabled" {
			continue
		}
		names, _, err := readMCPServerNames(e.Dir)
		if err != nil {
			continue
		}
		for n := range names {
			key := PortableMCPServerName(e.Key, n)
			if key != "" && out[key] == "" {
				out[key] = e.Key
			}
		}
	}
	return out
}
