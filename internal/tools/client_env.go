package tools

import (
	"slices"
	"strings"
)

// ClientEnvironment mirrors agent.session_client_env. The credential-name
// filter applies even to extra variables explicitly listed in the profile.
func ClientEnvironment(environ, extra []string, local bool) map[string]string {
	kept := map[string]string{}
	for _, entry := range environ {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || k == "" {
			continue
		}
		switch k {
		case "HERMES_EPHEMERAL_SYSTEM_PROMPT", "HERMES_INFERENCE_PROVIDER":
		case "HERMES_PREFILL_MESSAGES_FILE", "HERMES_ENABLE_PROJECT_PLUGINS":
			if !local {
				continue
			}
		default:
			if !local || strings.HasPrefix(k, "HERMES_") || isSecretEnvName(k) {
				continue
			}
			switch k {
			case "PATH", "VIRTUAL_ENV", "GOPATH", "GOROOT", "CARGO_HOME", "RUSTUP_HOME", "JAVA_HOME":
			default:
				if !strings.HasPrefix(k, "CONDA_") && !strings.HasPrefix(k, "NODE_") && !strings.HasPrefix(k, "NVM_") && !strings.HasPrefix(k, "PYENV_") && !slices.Contains(extra, k) {
					continue
				}
			}
		}
		kept[k] = v
	}
	return kept
}
