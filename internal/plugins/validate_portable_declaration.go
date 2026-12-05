package plugins

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Official hermes_platform.declaration location / liveness gates (typography only).
var (
	endpointPathRE = regexp.MustCompile(`^/[A-Za-z0-9._~/-]*$`)
	keyNameRE      = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	winDriveRE     = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
)

var appPresenceKinds = map[string]bool{"executable": true, "bundle": true}

var appOSFamilies = []string{"win32", "darwin", "linux"}

// locationKindSpec mirrors official LOCATION_KINDS (declaration shape only — no resolve I/O).
type locationKindSpec struct {
	onlyOn    string // "" = any
	key       string
	yields    string
	needsFile bool
}

var locationKinds = map[string]locationKindSpec{
	"command":             {key: "name", yields: "executable"},
	"uninstall_registry":  {onlyOn: "win32", key: "display_name_prefix", yields: "executable", needsFile: true},
	"app_bundle":          {onlyOn: "darwin", key: "name", yields: "bundle"},
	"flatpak":             {onlyOn: "linux", key: "app_id", yields: "executable"},
	"snap":                {onlyOn: "linux", key: "name", yields: "executable"},
}

func sortedLocationKindNames() []string {
	out := make([]string, 0, len(locationKinds))
	for k := range locationKinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// locationIsRooted is official location_is_rooted.
func locationIsRooted(location, osf string) bool {
	norm := strings.ReplaceAll(location, "\\", "/")
	for _, part := range strings.Split(norm, "/") {
		if part == ".." {
			return false
		}
	}
	if strings.Contains(location, "://") {
		return false
	}
	if strings.HasPrefix(location, "~") || strings.HasPrefix(location, "%") || strings.HasPrefix(location, "$") {
		return true
	}
	if osf == "win32" {
		return winDriveRE.MatchString(location)
	}
	return strings.HasPrefix(location, "/")
}

// isRelativeName is official _is_relative_name.
func isRelativeName(value any, allowDirs bool) bool {
	s, ok := value.(string)
	if !ok {
		return false
	}
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "://") {
		return false
	}
	parts := strings.Split(strings.ReplaceAll(s, "\\", "/"), "/")
	for _, p := range parts {
		if p == ".." || p == "" {
			return false
		}
	}
	if !allowDirs && len(parts) != 1 {
		return false
	}
	if strings.Contains(parts[0], ":") {
		return false
	}
	return true
}

func validateAppBlocks(where string, app map[string]any) error {
	for k := range app {
		ok := false
		for _, osf := range appOSFamilies {
			if k == osf {
				ok = true
				break
			}
		}
		if !ok {
			unknown := make([]string, 0)
			for key := range app {
				found := false
				for _, osf := range appOSFamilies {
					if key == osf {
						found = true
						break
					}
				}
				if !found {
					unknown = append(unknown, key)
				}
			}
			sort.Strings(unknown)
			return fmt.Errorf("%s: app has unknown OS keys %v; use %v", where, unknown, appOSFamilies)
		}
	}
	for _, osf := range appOSFamilies {
		block := appOSBlock(app, osf)
		if block == nil {
			continue
		}
		if err := validateAppOSBlock(where, osf, block); err != nil {
			return err
		}
	}
	return nil
}

func validateAppOSBlock(where, osf string, block map[string]any) error {
	presence := asString(block["presence"])
	if !appPresenceKinds[presence] {
		return fmt.Errorf("%s: app.%s.presence must be one of ('executable', 'bundle')", where, osf)
	}
	if err := validateAppLocation(where, osf, presence, block["location"]); err != nil {
		return err
	}
	// version kind OS constraints (always, not only with min_version)
	vk := versionKindOf(block)
	if onlyOn, ok := appVersionKinds[vk]; !ok {
		return fmt.Errorf("%s: app.%s.version.kind must be one of %v", where, osf, sortedKeys(appVersionKinds))
	} else if onlyOn != "" && onlyOn != osf {
		return fmt.Errorf("%s: app.%s.version.kind %q is only valid under app.%s", where, osf, vk, onlyOn)
	}
	if vk == "uninstall_registry" && versionDisplayNamePrefix(block) == "" {
		return fmt.Errorf("%s: app.%s.version.display_name_prefix is required for uninstall_registry", where, osf)
	}
	return validateAppLiveness(where, osf, block)
}

func validateAppLocation(where, osf, presence string, raw any) error {
	label := fmt.Sprintf("app.%s.location", osf)
	switch loc := raw.(type) {
	case string:
		return validateOneLocation(where, osf, presence, label, loc)
	case []any:
		if len(loc) == 0 {
			return fmt.Errorf("%s: %s is required", where, label)
		}
		for i, item := range loc {
			itemLabel := fmt.Sprintf("%s[%d]", label, i)
			if err := validateOneLocation(where, osf, presence, itemLabel, item); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("%s: %s is required", where, label)
	}
}

func validateOneLocation(where, osf, presence, label string, raw any) error {
	if s, ok := raw.(string); ok {
		path := strings.TrimSpace(s)
		if path == "" {
			return fmt.Errorf("%s: %s is required", where, label)
		}
		if !locationIsRooted(path, osf) || strings.Contains(path, "**") {
			return fmt.Errorf("%s: %s must be absolute or start with ~ / %%VAR%% / $VAR, without '..', '**' or a URL scheme", where, label)
		}
		return nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("%s: %s must be a path or a mapping with kind one of %v", where, label, sortedLocationKindNames())
	}
	kind := asString(m["kind"])
	spec, ok := locationKinds[kind]
	if !ok {
		return fmt.Errorf("%s: %s must be a path or a mapping with kind one of %v", where, label, sortedLocationKindNames())
	}
	if spec.onlyOn != "" && spec.onlyOn != osf {
		return fmt.Errorf("%s: %s kind %q is only valid under app.%s", where, label, kind, spec.onlyOn)
	}
	if spec.yields != presence {
		return fmt.Errorf("%s: %s kind %q needs app.%s.presence %s", where, label, kind, osf, spec.yields)
	}
	if !isRelativeName(m[spec.key], false) {
		return fmt.Errorf("%s: %s.%s must be a bare name", where, label, spec.key)
	}
	if spec.needsFile && !isRelativeName(m["file"], true) {
		return fmt.Errorf("%s: %s.file must be a relative path inside the install folder", where, label)
	}
	return nil
}

func validateAppLiveness(where, osf string, block map[string]any) error {
	raw, has := block["liveness"]
	var live map[string]any
	if !has || raw == nil {
		live = map[string]any{"kind": "none"}
	} else {
		m, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: 'app.%s.liveness' must be a mapping", where, osf)
		}
		live = m
	}
	lkind := asString(live["kind"])
	if lkind == "" {
		lkind = "none"
	}
	if lkind != "none" && lkind != "server_json" {
		return fmt.Errorf("%s: app.%s.liveness.kind must be one of ('server_json', 'none')", where, osf)
	}
	lpath := asString(live["path"])
	if lkind == "server_json" {
		if strings.TrimSpace(lpath) == "" {
			return fmt.Errorf("%s: app.%s.liveness.path is required for server_json", where, osf)
		}
		if !locationIsRooted(strings.TrimSpace(lpath), osf) {
			return fmt.Errorf("%s: app.%s.liveness.path must be absolute or start with ~ / %%VAR%% / $VAR, without '..' or a URL scheme", where, osf)
		}
	}
	epath := asString(live["endpoint_path"])
	if epath == "" {
		epath = "/mcp"
	}
	if !endpointPathRE.MatchString(epath) || hasDotDotSegment(epath) {
		return fmt.Errorf("%s: app.%s.liveness.endpoint_path must be a plain path starting with '/' (no userinfo, query, scheme, or whitespace)", where, osf)
	}
	for _, keyName := range []string{"pid_key", "url_key", "token_key"} {
		keyVal := asString(live[keyName])
		if keyVal != "" && !keyNameRE.MatchString(keyVal) {
			return fmt.Errorf("%s: app.%s.liveness.%s must be a simple key name", where, osf, keyName)
		}
	}
	return nil
}

func hasDotDotSegment(epath string) bool {
	for _, p := range strings.Split(epath, "/") {
		if p == ".." {
			return true
		}
	}
	return false
}

// locationCandidates returns rooted path strings for availability presence checks.
// Mapping location kinds are declaration-validated only (resolve I/O leftover).
func locationCandidates(block map[string]any) []string {
	if block == nil {
		return nil
	}
	switch v := block["location"].(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			return []string{v}
		}
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
