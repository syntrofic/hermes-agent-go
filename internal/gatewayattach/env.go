package gatewayattach

import "os"

// ClientLaunchEnv is official CLIENT_LAUNCH_ENV: launch policy that must not
// become daemon-wide defaults if attach starts an owner.
var ClientLaunchEnv = []string{
	"HERMES_MODEL", "HERMES_INFERENCE_MODEL", "HERMES_TUI_PROVIDER", "HERMES_INFERENCE_PROVIDER",
	"HERMES_TUI_TOOLSETS", "HERMES_TUI_SKILLS", "HERMES_CWD", "TERMINAL_CWD", "HERMES_YOLO",
	"HERMES_ACCEPT_HOOKS", "HERMES_TUI_CHECKPOINTS", "HERMES_TUI_PASS_SESSION_ID", "HERMES_KANBAN_BOARD",
	"HERMES_TUI_CLIENT_ENV",
}

// ScrubClientLaunchEnv drops ClientLaunchEnv from this process. Official
// scrub_client_launch_env, used by hermes gateway attach and Ink's bootstrap
// before a start may inherit os.Environ.
func ScrubClientLaunchEnv() {
	for _, key := range ClientLaunchEnv {
		os.Unsetenv(key)
	}
}
