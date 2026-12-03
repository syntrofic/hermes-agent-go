package gateway

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Profile is official list_profiles / hermes gateway list input (P8b subset).
type Profile struct {
	Name           string
	Path           string
	IsDefault      bool
	GatewayRunning bool
	PID            int
}

// ActiveProfileName is official get_active_profile_name: "default" when
// HERMES_HOME is the default root, the profiles/<name> leaf, else "custom".
func ActiveProfileName() string {
	resolved := home.Dir()
	root := home.DefaultRoot()
	if samePath(resolved, root) {
		return "default"
	}
	parent := filepath.Dir(resolved)
	if filepath.Base(parent) == "profiles" && samePath(filepath.Dir(parent), root) {
		return filepath.Base(resolved)
	}
	return "custom"
}

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}

// ListProfiles is official list_profiles (default + live named), with
// liveness from each home's gateway.pid only (no multiplexer leftover).
func ListProfiles() []Profile {
	root := home.DefaultRoot()
	var out []Profile
	if st, err := os.Stat(root); err == nil && st.IsDir() {
		snap := ProbeHome(root)
		out = append(out, Profile{
			Name: "default", Path: root, IsDefault: true,
			GatewayRunning: snap.Running,
			PID:            firstPID(snap),
		})
	}
	entries, err := os.ReadDir(filepath.Join(root, "profiles"))
	if err != nil {
		return out
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		if name == "default" {
			continue
		}
		dir := filepath.Join(root, "profiles", name)
		if !home.NamedProfileIsLive(dir) {
			continue
		}
		if _, err := home.CanonValid(name); err != nil {
			continue
		}
		snap := ProbeHome(dir)
		out = append(out, Profile{
			Name: name, Path: dir, IsDefault: false,
			GatewayRunning: snap.Running,
			PID:            firstPID(snap),
		})
	}
	return out
}

func firstPID(s Snapshot) int {
	if len(s.PIDs) == 0 {
		return 0
	}
	return s.PIDs[0]
}

func currentLabel(name, current string) string {
	if name == current {
		return name + " (current)"
	}
	return name
}

func trimBOM(s string) string {
	return strings.TrimPrefix(s, "\ufeff")
}
