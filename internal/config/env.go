package config

import (
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

var envShapeRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

var envNameDenyPrefixes = []string{"LD_", "DYLD_", "GIT_CONFIG_"}

var envNameDenylist = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`
LD_PRELOAD LD_LIBRARY_PATH LD_AUDIT LD_DEBUG
DYLD_INSERT_LIBRARIES DYLD_LIBRARY_PATH DYLD_FRAMEWORK_PATH
DYLD_FALLBACK_LIBRARY_PATH DYLD_FALLBACK_FRAMEWORK_PATH
PYTHONPATH PYTHONHOME PYTHONSTARTUP PYTHONUSERBASE
PYTHONEXECUTABLE PYTHONNOUSERSITE PYTHONBREAKPOINT PYTHONCASEOK
NODE_OPTIONS NODE_PATH
PERL5OPT PERL5LIB PERLLIB RUBYOPT RUBYLIB CLASSPATH
JAVA_TOOL_OPTIONS _JAVA_OPTIONS JDK_JAVA_OPTIONS
GOFLAGS RUSTFLAGS
PATH SHELL BROWSER EDITOR VISUAL PAGER MANPAGER
GIT_SSH_COMMAND GIT_EXEC_PATH GIT_SHELL
GIT_SSH GIT_ASKPASS SSH_ASKPASS SUDO_ASKPASS
GIT_EDITOR GIT_SEQUENCE_EDITOR GIT_PAGER GIT_EXTERNAL_DIFF
GIT_PROXY_COMMAND GIT_TEMPLATE_DIR GIT_DIR
BASH_ENV ENV ZDOTDIR PROMPT_COMMAND VIMINIT EXINIT
HERMES_HOME HERMES_PROFILE HERMES_CONFIG HERMES_ENV
HERMES_CONFIG_PATH HERMES_ENV_PATH
HERMES_OPTIONAL_MCPS
HERMES_YOLO_MODE HERMES_ACCEPT_HOOKS HERMES_REDACT_SECRETS
HERMES_INTERACTIVE HERMES_EXEC_ASK HERMES_GATEWAY_SESSION
HERMES_CRON_SESSION HERMES_SINGLE_QUERY_SESSION
HERMES_SESSION_KEY HERMES_SESSION_PLATFORM
GATEWAY_STATUS_REPORT_URL HERMES_INSTALL_STATE_DIR HERMES_MANAGED_DIR
`) {
		envNameDenylist[k] = true
	}
}

func policyName(key string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(key)
	}
	return key
}

// ValidateEnvName is validate_env_var_name_for_write.
func ValidateEnvName(key string) error {
	if !dotenv.NameRE.MatchString(key) {
		return fmt.Errorf("Invalid environment variable name: %q", key)
	}
	n := policyName(key)
	if envNameDenylist[n] {
		return denyErr(key)
	}
	for _, p := range envNameDenyPrefixes {
		if strings.HasPrefix(n, p) {
			return denyErr(key)
		}
	}
	return nil
}

func denyErr(key string) error {
	return fmt.Errorf("Environment variable %q is on the writer denylist. Names that influence subprocess execution (LD_PRELOAD, PYTHONPATH, PATH, EDITOR, ...) or Hermes runtime location and security policy (HERMES_HOME, HERMES_YOLO_MODE, ...) cannot be persisted via the env writer. If you really need this, edit ~/.hermes/.env directly.", key)
}

// IsEnvSettingKey is config_env_routing.is_env_setting_key (shape + credential keys).
func IsEnvSettingKey(key string) bool {
	if strings.Contains(key, ".") {
		return false
	}
	if envShapeRe.MatchString(key) {
		return true
	}
	// Registered names in any case: treat credential/env-config keys as registered.
	return IsEnvConfigKey(key)
}

// GetEnvValue is get_env_value: os.Environ first, then ~/.hermes/.env.
func GetEnvValue(key string) (string, bool) {
	if v, ok := os.LookupEnv(key); ok {
		return v, true
	}
	v, ok := dotenv.ParseFile(home.EnvPath())[key]
	return v, ok
}

// GetEnvValuePreferDotenv is official get_env_value_prefer_dotenv: a key present
// in $HERMES_HOME/.env wins over a stale process export, even when the file
// value is empty.
func GetEnvValuePreferDotenv(key string) (string, bool) {
	if v, ok := dotenv.ParseFile(home.EnvPath())[key]; ok {
		return v, true
	}
	if v, ok := os.LookupEnv(key); ok {
		return v, true
	}
	return "", false
}

// SaveEnvValue is save_env_value (no process-scope publish beyond os.Setenv).
func SaveEnvValue(key, value string) error {
	if err := ValidateEnvName(key); err != nil {
		return err
	}
	if err := os.MkdirAll(home.Dir(), 0o755); err != nil {
		return err
	}
	if err := dotenv.Save(home.EnvPath(), key, value); err != nil {
		return err
	}
	_ = os.Setenv(key, value)
	return nil
}

// RemoveEnvValue is remove_env_value.
func RemoveEnvValue(key string) (bool, error) {
	if !dotenv.NameRE.MatchString(key) {
		return false, fmt.Errorf("Invalid environment variable name: %q", key)
	}
	found, err := dotenv.Remove(home.EnvPath(), key)
	if err != nil {
		return false, err
	}
	_ = os.Unsetenv(key)
	return found, nil
}
