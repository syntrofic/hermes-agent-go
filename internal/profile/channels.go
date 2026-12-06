package profile

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type channelIndex struct {
	platforms     []string
	prefixes      [][2]string // longest first already in dump
	declared      map[string]string
	policy        map[string]bool
	markers       []string
	shared        map[string][]string
	sharedActive  map[string]bool
	gatewayPolicy string
	ownerKeys     []string
}

func newChannelIndex(sourceDir string) *channelIndex {
	idx := &channelIndex{
		platforms: append([]string(nil), channelKey.Platforms...),
		declared:  channelKey.Declared,
		policy:    policySet,
		markers:   markerList,
		shared:    channelKey.Shared,
		gatewayPolicy: channelKey.GatewayPolicyID,
		ownerKeys: append([]string(nil), channelKey.GatewayOwnerKeys...),
	}
	for _, p := range channelKey.Prefixes {
		if len(p) == 2 {
			idx.prefixes = append(idx.prefixes, [2]string{p[0], p[1]})
		}
	}
	idx.sharedActive = sharedAdaptersActive(sourceDir, idx.shared)
	return idx
}

func (idx *channelIndex) platformFor(key string) string {
	pid := idx.declared[key]
	if pid == "" {
		for _, pp := range idx.prefixes {
			if strings.HasPrefix(key, pp[0]) {
				pid = pp[1]
				break
			}
		}
	}
	if pid == "" {
		return ""
	}
	shared := idx.shared[pid]
	if len(shared) > 0 {
		for _, pref := range shared {
			if strings.HasPrefix(key, pref) {
				if !idx.sharedActive[pid] && !idx.isPolicy(key) {
					return ""
				}
				break
			}
		}
	}
	return pid
}

func (idx *channelIndex) isPolicy(key string) bool {
	if idx.policy[key] {
		return true
	}
	for _, m := range idx.markers {
		if strings.Contains(key, m) {
			return true
		}
	}
	return false
}

func sharedAdaptersActive(sourceDir string, shared map[string][]string) map[string]bool {
	active := map[string]bool{}
	if sourceDir == "" {
		for pid := range shared {
			active[pid] = true
		}
		return active
	}
	raw := readYAMLMap(filepath.Join(sourceDir, "config.yaml"))
	env := envValues(filepath.Join(sourceDir, ".env"))
	creds := channelKey.EnableCredentials
	for pid := range shared {
		explicit := explicitEnabled(raw, pid)
		if explicit != nil {
			if *explicit {
				active[pid] = true
			}
			continue
		}
		need := creds[pid]
		if len(need) == 0 {
			continue
		}
		ok := true
		for _, n := range need {
			if env[n] == "" {
				ok = false
				break
			}
		}
		if ok {
			active[pid] = true
		}
	}
	return active
}

func explicitEnabled(raw *pyval.Map, pid string) *bool {
	if raw == nil {
		return nil
	}
	v, ok := raw.Get(pid)
	if !ok {
		return nil
	}
	m, ok := v.(*pyval.Map)
	if !ok {
		return nil
	}
	ev, ok := m.Get("enabled")
	if !ok {
		return nil
	}
	b := pyTruthy(ev)
	return &b
}

func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int64:
		return x != 0
	default:
		return true
	}
}

func envValues(path string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		m := envLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key := m[1]
		rest := strings.TrimSpace(line[len(m[0]):])
		if i := strings.IndexByte(rest, '#'); i >= 0 {
			// keep value before inline comment only if unquoted — dotenv-simple: take raw
		}
		out[key] = strings.Trim(rest, " \t\"'")
	}
	return out
}

func readYAMLMap(path string) *pyval.Map {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	v, err := pyval.FromYAML([]byte(strings.TrimPrefix(string(b), "\ufeff")))
	if err != nil || v == nil {
		return nil
	}
	m, _ := v.(*pyval.Map)
	return m
}

func stripChannelEnvFile(envPath string, idx *channelIndex) map[string][]string {
	b, err := os.ReadFile(envPath)
	if err != nil {
		return nil
	}
	text := string(b)
	removed := map[string][]string{}
	var kept []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		// splitlines drops final empty if no trailing newline — handle below
		key := ""
		if m := envLineRe.FindStringSubmatch(line); m != nil {
			key = m[1]
		}
		platform := ""
		if key != "" {
			platform = idx.platformFor(key)
		}
		if key == "" || platform == "" {
			kept = append(kept, line)
		} else {
			removed[platform] = append(removed[platform], key)
		}
	}
	// Python splitlines: no trailing empty from final \n; we used Split which keeps trailing empty if ends with \n
	if strings.HasSuffix(text, "\n") && len(kept) > 0 && kept[len(kept)-1] == "" {
		kept = kept[:len(kept)-1]
	}
	if len(removed) > 0 {
		out := strings.Join(kept, "\n")
		if strings.HasSuffix(text, "\n") || len(kept) > 0 {
			out += "\n"
		}
		_ = os.WriteFile(envPath, []byte(out), 0o600)
	}
	return removed
}

func channelConfigPaths(raw *pyval.Map, platforms []string) [][]string {
	if raw == nil {
		return nil
	}
	var paths [][]string
	var gateway *pyval.Map
	if g, ok := raw.Get("gateway"); ok {
		gateway, _ = g.(*pyval.Map)
	}
	if _, ok := raw.Get("platforms"); ok {
		paths = append(paths, []string{"platforms"})
	}
	if gateway != nil {
		if _, ok := gateway.Get("platforms"); ok {
			paths = append(paths, []string{"gateway", "platforms"})
		}
	}
	for _, key := range channelKey.GatewayOwnerKeys {
		if _, ok := raw.Get(key); ok {
			paths = append(paths, []string{key})
		}
		if gateway != nil {
			if _, ok := gateway.Get(key); ok {
				paths = append(paths, []string{"gateway", key})
			}
		}
	}
	for _, pid := range platforms {
		if _, ok := raw.Get(pid); ok {
			paths = append(paths, []string{pid})
		}
		if gateway != nil {
			if _, ok := gateway.Get(pid); ok {
				paths = append(paths, []string{"gateway", pid})
			}
		}
	}
	return paths
}

func stripChannelConfig(configPath string, idx *channelIndex) []string {
	raw := readYAMLMap(configPath)
	if raw == nil {
		return nil
	}
	paths := channelConfigPaths(raw, idx.platforms)
	if len(paths) == 0 {
		return nil
	}
	var removed []string
	for _, path := range paths {
		node := raw
		for _, seg := range path[:len(path)-1] {
			v, _ := node.Get(seg)
			node, _ = v.(*pyval.Map)
			if node == nil {
				break
			}
		}
		if node != nil {
			node.Delete(path[len(path)-1])
			removed = append(removed, strings.Join(path, "."))
		}
	}
	if g, ok := raw.Get("gateway"); ok {
		if gm, ok := g.(*pyval.Map); ok && len(gm.Keys) == 0 {
			raw.Delete("gateway")
		}
	}
	_ = atomicReplaceYAML(configPath, raw)
	return removed
}

func stripChannelSettings(profileDir string, includeState bool, sourceDir string) map[string][]string {
	idx := newChannelIndex(sourceDir)
	stripped := stripChannelEnvFile(filepath.Join(profileDir, ".env"), idx)
	if stripped == nil {
		stripped = map[string][]string{}
	}
	if paths := stripChannelConfig(filepath.Join(profileDir, "config.yaml"), idx); len(paths) > 0 {
		stripped["config"] = paths
	}
	if includeState {
		var dropped []string
		for _, entry := range channelStateEntries(profileDir, idx) {
			removeEntry(entry)
			dropped = append(dropped, filepath.Base(entry))
		}
		if len(dropped) > 0 {
			stripped["state"] = dropped
		}
	}
	return stripped
}

func channelStateEntries(root string, idx *channelIndex) []string {
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	fixed := map[string]bool{"platforms": true, "pairing": true, "whatsapp": true, "gateway": true,
		"channel_directory.json": true, "channel_aliases.json": true}
	var prefixes []string
	for _, pid := range idx.platforms {
		prefixes = append(prefixes, pid+"_")
	}
	var out []string
	for _, e := range ents {
		name := e.Name()
		ok := fixed[name]
		if !ok {
			for _, p := range prefixes {
				if strings.HasPrefix(name, p) {
					ok = true
					break
				}
			}
		}
		if ok {
			out = append(out, filepath.Join(root, name))
		}
	}
	sort.Strings(out)
	return out
}

func removeEntry(p string) {
	st, err := os.Lstat(p)
	if err != nil {
		return
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		_ = os.Remove(p)
		return
	}
	_ = os.RemoveAll(p)
}

func channelPlatformsConfigured(profileDir string) []string {
	idx := newChannelIndex(profileDir)
	found := map[string]bool{}
	envPath := filepath.Join(profileDir, ".env")
	if b, err := os.ReadFile(envPath); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if m := envLineRe.FindStringSubmatch(line); m != nil {
				if p := idx.platformFor(m[1]); p != "" && p != idx.gatewayPolicy {
					found[p] = true
				}
			}
		}
	}
	raw := readYAMLMap(filepath.Join(profileDir, "config.yaml"))
	for _, path := range channelConfigPaths(raw, idx.platforms) {
		node := raw
		var ok bool
		for _, seg := range path {
			var v any
			v, ok = node.Get(seg)
			if !ok {
				break
			}
			if m, isMap := v.(*pyval.Map); isMap {
				node = m
			} else {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		last := path[len(path)-1]
		if last == "platforms" {
			for _, k := range node.Keys {
				found[k] = true
			}
		} else {
			for _, pid := range idx.platforms {
				if last == pid {
					found[pid] = true
				}
			}
		}
	}
	out := make([]string, 0, len(found))
	for k := range found {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func formatStrippedNotice(profile string, platforms []string, cloneFlag string) []string {
	if len(platforms) == 0 {
		return nil
	}
	return []string{
		"Messaging channels were NOT cloned (" + strings.Join(platforms, ", ") + "): a copied bot token or allowlist would make two gateways fight over one bot.",
		"  Configure this profile's own bots:  hermes -p " + profile + " setup   (or the dashboard Messaging page)",
		"  To copy the source's channels anyway:  hermes profile create " + profile + " " + cloneFlag + " --clone-channels",
	}
}
