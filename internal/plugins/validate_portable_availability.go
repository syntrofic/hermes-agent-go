package plugins

import (
	"fmt"
	"sort"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var dottedVersionRE = regexp.MustCompile(`^[0-9]{1,9}(?:\.[0-9]{1,9})*$`)

// version kinds and the only OS family that may declare them ("" = any).
var appVersionKinds = map[string]string{
	"none":                "",
	"plist":               "darwin",
	"pe_resource":         "win32",
	"uninstall_registry":  "win32",
}

type availResult struct {
	state, version, path string
}

func formatAvailDetail(r availResult) string {
	detail := r.state
	if r.version != "" {
		detail += ", version " + r.version
	}
	if r.path != "" {
		detail += ", path " + r.path
	}
	return detail
}

func versionParts(version string) ([]int, bool) {
	if !dottedVersionRE.MatchString(version) {
		return nil, false
	}
	parts := strings.Split(version, ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

func versionAtLeast(found, minimum string) bool {
	a, okA := versionParts(found)
	b, okB := versionParts(minimum)
	if !okA || !okB {
		return false
	}
	width := len(a)
	if len(b) > width {
		width = len(b)
	}
	for len(a) < width {
		a = append(a, 0)
	}
	for len(b) < width {
		b = append(b, 0)
	}
	for i := 0; i < width; i++ {
		if a[i] > b[i] {
			return true
		}
		if a[i] < b[i] {
			return false
		}
	}
	return true
}

func appOSBlock(app map[string]any, osf string) map[string]any {
	if app == nil {
		return nil
	}
	m, _ := app[osf].(map[string]any)
	return m
}

func versionKindOf(block map[string]any) string {
	if block == nil {
		return "none"
	}
	ver, _ := block["version"].(map[string]any)
	if ver == nil {
		return "none"
	}
	k := asString(ver["kind"])
	if k == "" {
		return "none"
	}
	return k
}

func locationString(block map[string]any) string {
	if block == nil {
		return ""
	}
	switch v := block["location"].(type) {
	case string:
		return v
	default:
		return "" // list locations leftover
	}
}

func presenceOK(block map[string]any, path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if st.Mode()&os.ModeSymlink != 0 {
		evaluated, err := filepath.EvalSymlinks(path)
		if err != nil {
			return false
		}
		path = evaluated
		st, err = os.Lstat(path)
		if err != nil {
			return false
		}
	}
	presence := asString(block["presence"])
	if presence == "bundle" {
		return st.IsDir() && fileExistsRegular(filepath.Join(path, "Contents", "Info.plist"))
	}
	return st.Mode().IsRegular()
}

func fileExistsRegular(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode()&os.ModeSymlink == 0 && st.Mode().IsRegular()
}

func inspectVersion(block map[string]any, path string) (string, bool) {
	switch versionKindOf(block) {
	case "none":
		return "", false
	case "plist":
		return readPlistVersion(path)
	case "pe_resource", "uninstall_registry":
		// Official: these Windows sources return UNAVAILABLE off win32 → no version value.
		if ver, ok := inspectWindowsVersion(block, path); ok {
			return ver, true
		}
		return "", false
	default:
		return "", false
	}
}

// inspectWindowsVersion is pe_resource / uninstall_registry. Off Windows, official is
// UNAVAILABLE; pe_resource may still read a FileVersion from a PE fixture without WinAPIs.
func inspectWindowsVersion(block map[string]any, path string) (string, bool) {
	switch versionKindOf(block) {
	case "pe_resource":
		return readPEFileVersion(path)
	case "uninstall_registry":
		return readUninstallRegistryVersionFixture(block)
	default:
		return "", false
	}
}

// validatePortableServerDeclaration is official parse_declaration subset for validate errors.
func validatePortableServerDeclaration(serverName string, raw map[string]any) error {
	where := fmt.Sprintf("plugin.json extension server '%s'", serverName)
	app, _ := raw["app"].(map[string]any)
	req, _ := raw["requires"].(map[string]any)
	if req == nil {
		return nil
	}
	if minRaw, has := req["min_version"]; has {
		minVer, ok := minRaw.(string)
		if !ok || !dottedVersionRE.MatchString(minVer) {
			return fmt.Errorf("%s: requires.min_version must be a dotted numeric string", where)
		}
		needsApp, _ := req["app"].(bool)
		if !needsApp {
			return fmt.Errorf("%s: requires.min_version needs requires.app: true", where)
		}
		if app == nil {
			return fmt.Errorf("%s: requires.app is true but the declaration has no 'app' block", where)
		}
		// Version kind OS constraints + unversioned check (linux alone with none).
		perOS := map[string]string{}
		for _, osf := range []string{"win32", "darwin", "linux"} {
			block := appOSBlock(app, osf)
			if block == nil {
				continue
			}
			vk := versionKindOf(block)
			if onlyOn, ok := appVersionKinds[vk]; !ok {
				return fmt.Errorf("%s: app.%s.version.kind must be one of %v", where, osf, sortedKeys(appVersionKinds))
			} else if onlyOn != "" && onlyOn != osf {
				return fmt.Errorf("%s: app.%s.version.kind %q is only valid under app.%s", where, osf, vk, onlyOn)
			}
			perOS[osf] = vk
			if vk == "uninstall_registry" && versionDisplayNamePrefix(block) == "" {
				return fmt.Errorf("%s: app.%s.version.display_name_prefix is required for uninstall_registry", where, osf)
			}
		}
		var unversioned []string
		for _, osf := range []string{"darwin", "linux", "win32"} {
			vk, ok := perOS[osf]
			if !ok {
				continue
			}
			if vk == "none" && (osf != "linux" || len(perOS) == 1) {
				unversioned = append(unversioned, osf)
			}
		}
		if len(unversioned) > 0 {
			return fmt.Errorf("%s: requires.min_version needs a version source under app.%s (kind is none)", where, unversioned[0])
		}
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func availabilityFor(raw map[string]any, osf string) availResult {
	if !requiresApp(raw) {
		return availResult{state: "no_requirements"}
	}
	app, _ := raw["app"].(map[string]any)
	block := appOSBlock(app, osf)
	if block == nil {
		return availResult{state: "unsupported_os"}
	}
	loc := locationString(block)
	lookedAt := loc
	if loc == "" {
		return availResult{state: "missing_app"}
	}
	if !presenceOK(block, loc) {
		return availResult{state: "missing_app", path: lookedAt}
	}
	// Resolve looked-at for display: prefer absolute without following escape (Abs/Clean).
	if abs, err := filepath.Abs(loc); err == nil {
		lookedAt = filepath.Clean(abs)
	}
	req, _ := raw["requires"].(map[string]any)
	minVer := ""
	if req != nil {
		minVer, _ = req["min_version"].(string)
	}
	vk := versionKindOf(block)
	if vk == "none" || minVer == "" {
		return availResult{state: "available", path: lookedAt}
	}
	ver, ok := inspectVersion(block, loc)
	if !ok || ver == "" {
		// Official: unreadable version with min_version → version_too_old (macOS invalid plist case)
		return availResult{state: "version_too_old", path: lookedAt}
	}
	if versionAtLeast(ver, minVer) {
		return availResult{state: "available", version: ver, path: lookedAt}
	}
	return availResult{state: "version_too_old", version: ver, path: lookedAt}
}

func refineAvailability(raw map[string]any) string {
	return formatAvailDetail(availabilityFor(raw, osFamily()))
}
