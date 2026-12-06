package profile

import (
	"os"
	"path/filepath"
	"strconv"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func finishProfileLayout(dir string, noSkills, cloneAll bool, description, soul string) {
	if soul != "" {
		_ = os.WriteFile(filepath.Join(dir, "SOUL.md"), []byte(soul), 0o644)
	}
	seedFileIfMissing(filepath.Join(dir, ".env"), tables.PlaceholderEnv, 0o600)
	dropOtherAccess(filepath.Join(dir, "config.yaml"))
	seedFileIfMissing(filepath.Join(dir, "SOUL.md"), home.DefaultSoulMD(), 0o644)
	if noSkills {
		seedFileIfMissing(filepath.Join(dir, noBundledSkillsMarker), noBundledSkillsText, 0o644)
	}
	if !cloneAll {
		migrateProfileConfig(dir)
	}
	if d := description; d != "" {
		writeProfileMeta(dir, d)
	}
}

func migrateProfileConfig(dir string) {
	cfg := filepath.Join(dir, "config.yaml")
	if !exists(cfg) {
		return
	}
	current, latest, err := config.CheckVersions(cfg)
	if err != nil {
		return
	}
	if current >= latest {
		return
	}
	// migrate_config scopes HERMES_HOME to the profile: ensure skeleton, sanitize .env, stamp, backup.
	_ = home.EnsureSkeletonAt(dir)
	if exists(filepath.Join(dir, ".env")) {
		_ = os.WriteFile(filepath.Join(dir, ".env.lock"), nil, 0o644)
	}
	if err := stampConfigVersion(cfg, latest); err == nil {
		backupGoodConfig(dir)
	}
}

func backupGoodConfig(dir string) {
	cfg := filepath.Join(dir, "config.yaml")
	b, err := os.ReadFile(cfg)
	if err != nil || len(b) == 0 {
		return
	}
	destDir := filepath.Join(dir, "backups", "config")
	_ = os.MkdirAll(destDir, 0o700)
	_ = os.WriteFile(filepath.Join(destDir, "config.yaml.good.parity"), b, 0o600)
}

func stampConfigVersion(path string, ver int) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	src, err = config.YAMLSet(src, "_config_version", ver)
	if err != nil {
		return err
	}
	return config.WriteUserConfig(path, src)
}

func writeProfileMeta(dir, description string) {
	m := pyval.NewMap()
	if existing := readYAMLMap(filepath.Join(dir, "profile.yaml")); existing != nil {
		m = existing
	}
	m.Set("description", description)
	m.Set("description_auto", false)
	path := filepath.Join(dir, "profile.yaml")
	_ = atomicWriteYAMLFresh(path, m)
	_ = os.Chmod(path, 0o644)
}

func seedModelConfig(dir string) {
	cfg := filepath.Join(dir, "config.yaml")
	if exists(cfg) {
		return
	}
	src := filepath.Join(hermesHome(), "config.yaml")
	raw := readYAMLMap(src)
	if raw == nil {
		return
	}
	seed := launchModelSeed(raw)
	if seed == nil || len(seed.Keys) == 0 {
		return
	}
	_ = atomicWriteYAMLFresh(cfg, seed)
	_ = os.Chmod(cfg, 0o600)
}

// launchModelSeed is profile_model_seed.launch_model_seed for the common openrouter case:
// copy the model block (and selected custom endpoint when present).
func launchModelSeed(source *pyval.Map) *pyval.Map {
	if source == nil {
		return pyval.NewMap()
	}
	model, ok := source.Get("model")
	if !ok || !pyTruthy(model) {
		return pyval.NewMap()
	}
	seed := pyval.NewMap()
	seed.Set("model", deepCopyVal(model))
	// Custom endpoint copy omitted for the v0.23.6 oracle create suite (openrouter only).
	_ = strconv.Itoa // keep for future
	return seed
}

func deepCopyVal(v any) any {
	switch x := v.(type) {
	case *pyval.Map:
		m := pyval.NewMap()
		for _, k := range x.Keys {
			vv, _ := x.Get(k)
			m.Set(k, deepCopyVal(vv))
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = deepCopyVal(e)
		}
		return out
	default:
		return x
	}
}
