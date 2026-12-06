package plugins

import (
	"path/filepath"
)

// TrustUpdateURL is official cmd_trust_update_url with a real sidecar write.
// Returns the plain success/nothing/error message and a non-nil error when the CLI
// should exit 1 (refuse). name is the user-facing identifier used in messages;
// dirKey is the install-metadata row key (directory basename / relative path key).
func TrustUpdateURL(home, name, dir string) (message string, fatal error) {
	meta := ReadInstallMetadata(home)
	key := filepath.Base(dir)
	// Nested keys: official uses target.name = Path.name = basename of the plugin dir.
	// For nested plugins the directory is still basename under plugins/<cat>/<name>.
	row, hasRow := meta[key]
	if !hasRow {
		return TrustUpdateNoProvenanceError(name), errFatal
	}
	saved := asString(row["update_url"])
	savedPresent := saved != ""
	manifest := readPluginManifest(dir)
	claimedRaw, claimedPresent := ClaimedUpdateURLFromManifest(manifest)
	claimed := ""
	if claimedPresent {
		claimed = claimedRaw
	}
	plan := PlanTrustUpdateURL(name, true, saved, savedPresent, claimed, claimedPresent)
	switch plan.Outcome {
	case TrustUpdateNothing:
		return plan.Message, nil
	case TrustUpdateRefuseHTTPS:
		return plan.Message, errFatal
	case TrustUpdateWouldTrust:
		if row == nil {
			row = map[string]any{}
		}
		if plan.NewURL == "" {
			delete(row, "update_url")
		} else {
			row["update_url"] = plan.NewURL
		}
		meta[key] = row
		if err := WriteInstallMetadata(home, meta); err != nil {
			return "Error: " + err.Error(), err
		}
		return plan.Message, nil
	default:
		return plan.Message, errFatal
	}
}

// errFatal marks a CLI exit-1 without being a real wrapped I/O error text.
var errFatal = errSentinel("fatal")

type errSentinel string

func (e errSentinel) Error() string { return string(e) }

func readPluginManifest(dir string) map[string]any {
	if p := nativeManifestFile(dir); p != "" {
		return loadYAMLManifest(p)
	}
	if m, ok := loadJSONManifest(filepath.Join(dir, "plugin.json")); ok {
		return m
	}
	return map[string]any{}
}
