package kanban

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// ProfileAuthor is official _profile_author / current_profile_name("user").
func ProfileAuthor() string {
	return profileIdentity("user")
}

func WorkerAuthor() string { return profileIdentity("worker") }

func profileIdentity(fallback string) string {
	// Official skips env pins under a hermes_home override; Go has no override API yet.
	for _, k := range []string{"HERMES_PROFILE_NAME", "HERMES_PROFILE"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	if name := activeProfileName(); name != "" {
		return name
	}
	return fallback
}

// activeProfileName is profiles.get_active_profile_name.
func activeProfileName() string {
	resolved := home.Dir()
	def := home.DefaultRoot()
	if samePath(resolved, def) {
		return "default"
	}
	profiles := filepath.Join(def, "profiles")
	rel, err := filepath.Rel(profiles, resolved)
	if err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) == 1 && parts[0] != "" {
			return parts[0]
		}
	}
	return "custom"
}

func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil {
		ra = a
	}
	if err2 != nil {
		rb = b
	}
	return filepath.Clean(ra) == filepath.Clean(rb)
}

// ListProfilesOnDisk is official list_profiles_on_disk.
func ListProfilesOnDisk() []string {
	root := home.DefaultRoot()
	names := map[string]bool{}
	if st, err := os.Stat(root); err == nil && st.IsDir() {
		names["default"] = true
	}
	profiles := filepath.Join(root, "profiles")
	ents, err := os.ReadDir(profiles)
	if err == nil {
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			if _, err := os.Stat(filepath.Join(profiles, e.Name(), "config.yaml")); err == nil {
				names[e.Name()] = true
			}
		}
	}
	out := make([]string, 0, len(names))
	for n := range names {
		out = append(out, n)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// CanonicalAssignee is official _canonical_assignee.
func CanonicalAssignee(assignee string) *string {
	assignee = strings.TrimSpace(assignee)
	if assignee == "" {
		return nil
	}
	canon, err := home.NormalizeProfileName(assignee)
	if err != nil {
		low := strings.ToLower(assignee)
		return &low
	}
	return &canon
}
