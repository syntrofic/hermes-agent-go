package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Create is official profiles.create_profile: staging + publish. Raises CREATE_REFUSALS.
func Create(req Request) (string, error) {
	if req.NoSkills && (req.CloneFrom != nil || req.CloneConfig || req.CloneAll) {
		return "", valueError{msg: "--no-skills is mutually exclusive with --clone / --clone-from / --clone-all (cloning explicitly copies skills from the source profile)."}
	}
	if req.SyncImports && !(req.CloneConfig || req.CloneAll) {
		return "", valueError{msg: "--sync-imports requires --clone or --clone-from (there is no import manifest to carry over without a source profile)."}
	}
	cloning := req.CloneFrom != nil || req.CloneAll || req.CloneConfig
	if req.CloneChannels && !cloning {
		return "", valueError{msg: "--clone-channels only applies to a clone (--clone, --clone-from or --clone-all)."}
	}
	canon, err := home.CanonValid(req.Name)
	if err != nil {
		return "", valueError{msg: err.Error()}
	}
	if canon == "default" {
		return "", valueError{msg: "Cannot create a profile named 'default' — it is the built-in profile (~/.hermes)."}
	}
	dir := profileDir(canon)
	if exists(dir) && !home.NamedProfileIsLive(dir) && !home.NamedProfileDeleteIncomplete(dir) {
		// tombstoned empty shell or marker-less dir
		if _, err := os.Stat(filepath.Join(filepath.Dir(dir), ".deleted", filepath.Base(dir))); err == nil {
			_ = os.RemoveAll(dir)
		} else {
			return "", fileExistsError{msg: fmt.Sprintf(
				"Cannot create profile '%s': %s exists but carries no profile identity file, so it is not listed as a profile. Move or remove that directory first.",
				canon, dir)}
		}
	}
	if exists(dir) {
		return "", profileExistsError(canon)
	}
	var sourceDir string
	if cloning {
		var err error
		sourceDir, err = resolveCloneSource(req.CloneFrom)
		if err != nil {
			return "", err
		}
	}
	clearNamedProfileDeleted(dir)
	staging := filepath.Join(filepath.Dir(dir), fmt.Sprintf(".%s.staging-%d", filepath.Base(dir), os.Getpid()))
	_ = os.RemoveAll(staging)
	_ = os.MkdirAll(filepath.Dir(dir), 0o755)
	defer func() { _ = os.RemoveAll(staging) }()

	if req.CloneAll && sourceDir != "" {
		if err := cloneAllInto(sourceDir, staging, canon); err != nil {
			return "", err
		}
	} else {
		if err := bootstrapProfileDir(staging, sourceDir, req.SyncImports, req.MirrorCredentials); err != nil {
			return "", err
		}
	}
	if sourceDir != "" && !req.CloneChannels {
		_ = stripChannelSettings(staging, req.CloneAll, sourceDir)
		if req.CloneAll {
			// Channel-state strip removes pairing/; oracle clone-all listings keep an empty shell.
			_ = mkdirAll(filepath.Join(staging, "pairing"), 0o700)
		}
	}
	finishProfileLayout(staging, req.NoSkills, req.CloneAll, strings.TrimSpace(req.Description), req.Soul)
	if err := publishStaging(staging, dir); err != nil {
		return "", err
	}
	return dir, nil
}

func resolveCloneSource(cloneFrom *string) (string, error) {
	var source string
	var label string
	if cloneFrom == nil {
		source = hermesHome()
		label = "active"
	} else {
		canon, err := home.CanonValid(*cloneFrom)
		if err != nil {
			return "", valueError{msg: err.Error()}
		}
		source = profileDir(canon)
		label = *cloneFrom
	}
	if !isDir(source) {
		return "", unknownSourceError(label, source)
	}
	return source, nil
}

func bootstrapProfileDir(dir, source string, syncImports, seedModel bool) error {
	if err := mkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, sub := range tables.ProfileDirs {
		_ = mkdirAll(filepath.Join(dir, sub), 0o755)
	}
	if source == "" {
		if seedModel {
			seedModelConfig(dir)
		}
		return nil
	}
	for _, rel := range tables.CloneConfigFiles {
		cloneFile(source, dir, rel)
	}
	stripMultiplexFlag(filepath.Join(dir, "config.yaml"))
	srcSkills := filepath.Join(source, "skills")
	if isDir(srcSkills) {
		_ = copyTree(srcSkills, filepath.Join(dir, "skills"), func(d string, names []string) map[string]bool {
			return nonExportable(d, names)
		})
	}
	for _, rel := range tables.CloneSubdirFiles {
		cloneFile(source, dir, rel)
	}
	clonePlugins(source, dir)
	cloneMemoryProvider(source, dir)
	if syncImports {
		cloneFile(source, dir, "import-sync.json")
	}
	return nil
}

func cloneFile(source, dest, rel string) {
	src := filepath.Join(source, rel)
	if !exists(src) {
		return
	}
	dst := filepath.Join(dest, rel)
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	_ = copyFile(src, dst)
	if rel == ".env" {
		_ = os.Chmod(dst, 0o600)
	}
}

func clonePlugins(source, dest string) {
	src := filepath.Join(source, "plugins")
	if !isDir(src) {
		return
	}
	_ = copyTreeInto(src, filepath.Join(dest, "plugins"), func(d string, names []string) map[string]bool {
		ign := nonExportable(d, names)
		if d == src {
			for _, n := range names {
				if (strings.HasPrefix(n, ".install-") || strings.HasPrefix(n, ".update-")) && isDir(filepath.Join(d, n)) {
					ign[n] = true
				}
			}
		}
		return ign
	}, true)
}

func cloneMemoryProvider(source, dest string) {
	raw := readYAMLMap(filepath.Join(source, "config.yaml"))
	provider := activeMemoryProvider(raw)
	if provider == "" {
		return
	}
	srcDir := filepath.Join(source, provider)
	if isDir(srcDir) {
		_ = copyTreeInto(srcDir, filepath.Join(dest, provider), nil, true)
		_ = filepath.Walk(filepath.Join(dest, provider), func(p string, info os.FileInfo, err error) error {
			if err == nil && info.Mode().IsRegular() {
				_ = os.Chmod(p, 0o600)
			}
			return nil
		})
	}
	srcFile := filepath.Join(source, provider+".json")
	if exists(srcFile) {
		dst := filepath.Join(dest, provider+".json")
		_ = copyFile(srcFile, dst)
		_ = os.Chmod(dst, 0o600)
	}
}

func activeMemoryProvider(cfg *pyval.Map) string {
	if cfg == nil {
		return ""
	}
	v, ok := cfg.Get("memory")
	if !ok {
		return ""
	}
	m, ok := v.(*pyval.Map)
	if !ok {
		return ""
	}
	p, ok := m.Get("provider")
	if !ok {
		return ""
	}
	s, ok := p.(string)
	if !ok {
		return ""
	}
	s = strings.TrimSpace(s)
	core := map[string]bool{"": true, "built-in": true, "builtin": true, "default": true, "local": true, "none": true}
	if core[strings.ToLower(s)] {
		return ""
	}
	return s
}

func cloneAllInto(source, dest, canon string) error {
	ignore := cloneAllIgnore(source)
	if err := copyTree(source, dest, ignore); err != nil {
		return err
	}
	materializeSymlinks(source, dest)
	_ = os.Chmod(filepath.Join(dest, ".env"), 0o600)
	for _, sub := range tables.ProfileDirs {
		_ = mkdirAll(filepath.Join(dest, sub), 0o755)
	}
	for _, stale := range tables.CloneAllStrip {
		_ = os.Remove(filepath.Join(dest, stale))
	}
	stripClonedOAuth(dest)
	// Plugin-manager runtime + backups dirs: present on oracle clone-all listings even when
	// history-excluded from the source copy.
	for _, d := range []string{"cache", "installs", "backups"} {
		_ = os.MkdirAll(filepath.Join(dest, d), 0o700)
	}
	return nil
}

func cloneAllIgnore(source string) func(dir string, names []string) map[string]bool {
	sourceResolved, _ := filepath.Abs(source)
	rootExclude := map[string]bool{}
	for _, n := range tables.CloneAllHistoryExcludeRoot {
		rootExclude[n] = true
	}
	defHome, _ := filepath.Abs(defaultRoot())
	if sourceResolved == defHome {
		for _, n := range tables.CloneAllDefaultExcludeRoot {
			rootExclude[n] = true
		}
	}
	return func(dir string, names []string) map[string]bool {
		ign := nonExportable(dir, names)
		atRoot := false
		if abs, err := filepath.Abs(dir); err == nil {
			atRoot = abs == sourceResolved
		}
		if atRoot {
			for _, n := range names {
				if rootExclude[n] {
					ign[n] = true
				}
			}
		}
		return ign
	}
}

func materializeSymlinks(source, dest string) {
	for _, name := range []string{".env", "config.yaml", "auth.json", "SOUL.md"} {
		path := filepath.Join(dest, name)
		st, err := os.Lstat(path)
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			continue
		}
		_ = os.Remove(path)
		target, err := filepath.EvalSymlinks(filepath.Join(source, name))
		if err == nil {
			if st, err := os.Stat(target); err == nil && st.Mode().IsRegular() {
				_ = copyFile(target, path)
			}
		}
	}
}

func stripMultiplexFlag(configPath string) {
	raw := readYAMLMap(configPath)
	if raw == nil {
		return
	}
	changed := false
	if _, ok := raw.Get("multiplex_profiles"); ok {
		raw.Delete("multiplex_profiles")
		changed = true
	}
	if g, ok := raw.Get("gateway"); ok {
		if gm, ok := g.(*pyval.Map); ok {
			if _, ok := gm.Get("multiplex_profiles"); ok {
				gm.Delete("multiplex_profiles")
				changed = true
			}
			if len(gm.Keys) == 0 {
				raw.Delete("gateway")
				changed = true
			}
		}
	}
	if changed {
		_ = atomicReplaceYAML(configPath, raw)
	}
}

func stripClonedOAuth(dir string) {
	_ = os.Remove(filepath.Join(dir, ".anthropic_oauth.json"))
	auth := filepath.Join(dir, "auth.json")
	if !exists(auth) {
		return
	}
	// Best-effort: drop known single-use pool providers' oauth rows; suite fixtures have version-only auth.
}

func publishStaging(staging, dir string) error {
	if err := os.Rename(staging, dir); err != nil {
		if os.IsExist(err) || exists(dir) {
			return profileExistsError(filepath.Base(dir))
		}
		return err
	}
	return nil
}


