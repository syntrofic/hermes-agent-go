package plugins

import (
	"os"
	"path/filepath"
)

// Provenance class values match official ProvenanceClass (plugins_provenance.py).
const (
	ProvenanceGit        = "git"
	ProvenanceManual     = "manual"
	ProvenanceSelfCloned = "self-cloned"
	ProvenanceDrift      = "drift"
)

// ClassifyProvenance is the official 2x2 over install-metadata row presence and
// a .git marker under the plugin dir. Read-only; never writes sidecar, never
// runs git, never imports plugin code. Symlink .git that escapes the plugin
// dir is treated as absent (safer than following out of the fixture root).
func ClassifyProvenance(dir string, meta InstallMetadata) string {
	if dir == "" || !IsPluginDir(dir) {
		return ""
	}
	hasGit := gitMarkerPresent(dir)
	hasRow := false
	if meta != nil {
		if rec, ok := meta[filepath.Base(dir)]; ok && rec != nil {
			hasRow = true
		}
	}
	switch {
	case hasRow && hasGit:
		return ProvenanceGit
	case hasRow && !hasGit:
		return ProvenanceDrift
	case !hasRow && hasGit:
		return ProvenanceSelfCloned
	default:
		return ProvenanceManual
	}
}

func gitMarkerPresent(pluginDir string) bool {
	p := filepath.Join(pluginDir, ".git")
	st, err := os.Lstat(p)
	if err != nil {
		return false
	}
	if st.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(p)
		if err != nil || !underDir(pluginDir, target) {
			return false
		}
		_, err = os.Stat(target)
		return err == nil
	}
	return true
}

// showProvenanceSubrow is official Rich-table gate: Source column is bare
// discovery "user"/"git" (not catalog:/git pinned@) and klass is not "git".
func showProvenanceSubrow(sourceLabel, klass string) bool {
	if klass == "" || klass == ProvenanceGit {
		return false
	}
	return sourceLabel == "user" || sourceLabel == "git"
}
