package onboarding

import (
	"os"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli.onboarding_run + a sandbox-friendly install_state.fresh
// (marker under $HOME/.local/state/nous-research/.machine; root evidence).

// ProfileBuildFlag is agent.onboarding.PROFILE_BUILD_FLAG.
const ProfileBuildFlag = "profile_build_offered"

// RootConfigPath is the root profile's config.yaml (get_default_hermes_root).
func RootConfigPath() string { return filepath.Join(home.DefaultRoot(), "config.yaml") }

// ShouldRun is onboarding_run.should_run.
func ShouldRun(assumeFresh bool) bool {
	if v, ok := ExplicitRun(); ok {
		return v
	}
	return assumeFresh || ProbeFresh()
}

// ExplicitRun reads onboarding.run from the root effective-user config (no defaults merge).
func ExplicitRun() (value bool, ok bool) {
	user, err := config.LoadUser(RootConfigPath())
	if err != nil || user == nil {
		return false, false
	}
	sec, _ := user.M["onboarding"].(*pyval.Map)
	if sec == nil {
		return false, false
	}
	v, exists := sec.M["run"]
	if !exists {
		return false, false
	}
	b, isBool := v.(bool)
	if !isBool {
		return false, false
	}
	return b, true
}

// ProbeFresh is install_state.probe().fresh for the HOME-scoped marker + root.
func ProbeFresh() bool {
	if fileExists(machineMarkerPath()) {
		return false
	}
	root := home.DefaultRoot()
	if rootOnboardingDone(root) {
		return false
	}
	if hasNamedProfile(root) {
		return false
	}
	return true
}

func machineMarkerPath() string {
	h := os.Getenv("HOME")
	if h == "" {
		h, _ = os.UserHomeDir()
	}
	return filepath.Join(h, ".local", "state", "nous-research", ".machine")
}

func rootOnboardingDone(root string) bool {
	user, err := config.LoadUser(filepath.Join(root, "config.yaml"))
	if err != nil || user == nil {
		return false
	}
	sec, _ := user.M["onboarding"].(*pyval.Map)
	if sec == nil {
		return false
	}
	v, ok := sec.M["run"].(bool)
	return ok && !v
}

func hasNamedProfile(root string) bool {
	ents, err := os.ReadDir(filepath.Join(root, "profiles"))
	if err != nil {
		return false
	}
	for _, e := range ents {
		if e.Name() == "" || e.Name()[0] == '.' {
			continue
		}
		if e.IsDir() {
			return true
		}
	}
	return false
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// SetRun persists onboarding.run (and optional seen.profile_build_offered).
func SetRun(value bool, markProfileOffered bool) error {
	edits := []config.KV{{Key: "onboarding.run", Value: value}}
	if markProfileOffered {
		edits = append(edits, config.KV{Key: "onboarding.seen." + ProfileBuildFlag, Value: true})
	}
	return config.WriteConfigKeys(RootConfigPath(), edits...)
}

// State is the TUI onboarding.state payload when not on the local desktop backend
// (eligible=false) and with no active onboarding chat.
func State(assumeFresh bool) map[string]any {
	return map[string]any{
		"run":        ShouldRun(assumeFresh),
		"eligible":   false, // serves_local_desktop_now is unset outside Desktop
		"session_id": nil,
		"run_id":     nil,
	}
}
