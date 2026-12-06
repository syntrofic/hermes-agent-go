package slash

import (
	"os"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// hermesHome is the HERMES_HOME the command writes under (Env override for tests).
func (e *Env) hermesHome() string {
	if e != nil && e.HermesHome != "" {
		return e.HermesHome
	}
	return home.Dir()
}

// writeConfigKey is config_backend.write_config_key on the file backend: the ruamel
// round-trip dump of the edited user document, keeping the file mode minus "other" bits
// (a new file is 0644 → 0640).
func writeConfigKey(path, dotted string, value any) error {
	src, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	user, err := config.LoadUser(path)
	if err != nil {
		return err
	}
	if err := config.SetNested(user, dotted, value); err != nil {
		return err
	}
	out, err := config.RoundTripMerge(src, user)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := config.WriteUserConfig(path, out); err != nil {
		return err
	}
	return os.Chmod(path, mode&^0o007)
}

// saveConfigValue is cli.save_config_value: write_config_key into HERMES_HOME/config.yaml,
// then chmod 0600 (config files hold API keys). False on any failure.
func (e *Env) saveConfigValue(dotted string, value any) bool {
	path := filepath.Join(e.hermesHome(), "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false
	}
	if err := writeConfigKey(path, dotted, value); err != nil {
		return false
	}
	_ = os.Chmod(path, 0o600)
	return true
}

// effectiveUserSection is load_user_config_effective(path, fail_closed=True).get(section):
// the user file (no defaults) with ${VAR} expansion and the managed overlay. ok=false when
// the file cannot be read or parsed.
func effectiveUserSection(hermesHome, section string) (*pyval.Map, bool) {
	user, err := config.LoadUser(filepath.Join(hermesHome, "config.yaml"))
	if err != nil {
		return nil, false
	}
	eff := config.ApplyManagedOverlay(config.ExpandEnvVars(user).(*pyval.Map))
	if m, ok := eff.M[section].(*pyval.Map); ok {
		return m, true
	}
	return pyval.NewMap(), true
}
