package cli

import (
	"os"
	"testing"
)

// isolatePetsTerminalEnv pins the env detect_terminal_graphics reads to the recorder's
// (TERM=dumb, no terminal-identifying variables), whatever terminal runs the tests.
func isolatePetsTerminalEnv(t *testing.T) {
	t.Setenv("TERM", "dumb")
	for _, k := range []string{"TERM_PROGRAM", "KITTY_WINDOW_ID", "WEZTERM_PANE", "ITERM_SESSION_ID"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

// Official v0.23.6 `hermes pets` recorded offline (scripts/oracle_suites/pets.json).
func TestPetsMatchOfficial(t *testing.T) {
	isolatePetsTerminalEnv(t)
	replayOracleHomeSuite(t, "pets.json")
}
