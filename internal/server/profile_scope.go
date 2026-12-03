package server

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// dashboardScope is official ?profile= typography: none/""/"current" stay on
// the process HERMES_HOME; a named id is resolved only under that process
// home's official profiles root. The real user ~/.hermes is never used as a
// discovery root.
type dashboardScope struct {
	Name string
	Home string
}

const (
	profileNameRule = "Use lowercase letters, numbers, '-' or '_', starting with a letter or number, up to 64 characters"
	deletedProfiles = ".deleted"
)

var (
	profileIDRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	profileInvalidRe = regexp.MustCompile(`[^a-z0-9_-]+`)
	reservedProfiles = map[string]bool{
		"hermes": true, "default": true, "test": true, "tmp": true, "root": true, "sudo": true,
	}
	profileIdentityMarkers = []string{"config.yaml", ".env", "SOUL.md", "profile.yaml", "auth.json", "state.db"}
)

func isCurrentProfileQuery(name string) bool {
	requested := strings.TrimSpace(name)
	return requested == "" || strings.EqualFold(requested, "current")
}

func servingScope() dashboardScope {
	return dashboardScope{Name: servingProfileName(), Home: home.Dir()}
}

// resolveSessionProfile is official sessions/cron typography: normalize the
// name, then 400 on an invalid/reserved id, 404 if it is not a live profile
// under the process profiles root. none/""/"current" stay on the process home.
func resolveSessionProfile(r *http.Request) (dashboardScope, int, any) {
	return resolveDashboardProfile(r.URL.Query().Get("profile"), true)
}

// resolveConfigProfile is official _resolve_profile_dir typography: current
// aliases stay on the process home; other names are validated as given
// (no case-fold) then resolved under the process profiles root.
func resolveConfigProfile(r *http.Request) (dashboardScope, int, any) {
	return resolveDashboardProfile(r.URL.Query().Get("profile"), false)
}

func resolveDashboardProfile(raw string, normalize bool) (dashboardScope, int, any) {
	if isCurrentProfileQuery(raw) {
		return servingScope(), 0, nil
	}
	name := strings.TrimSpace(raw)
	canon := name
	if normalize {
		var err any
		canon, err = officialNormalizeProfileName(name)
		if err != nil {
			return dashboardScope{}, http.StatusBadRequest, map[string]string{"detail": err.(string)}
		}
	}
	if err := officialValidateProfileName(canon); err != "" {
		return dashboardScope{}, http.StatusBadRequest, map[string]string{"detail": err}
	}
	homeDir, ok := liveProfileHome(canon)
	if !ok {
		return dashboardScope{}, http.StatusNotFound, map[string]string{"detail": "Profile '" + canon + "' does not exist."}
	}
	return dashboardScope{Name: canon, Home: homeDir}, 0, nil
}

func officialNormalizeProfileName(name string) (string, any) {
	stripped := strings.TrimSpace(name)
	if stripped == "" {
		return "", "profile name cannot be empty"
	}
	if strings.EqualFold(stripped, "default") {
		return "default", nil
	}
	return strings.ToLower(stripped), nil
}

func officialValidateProfileName(name string) string {
	if name == "default" {
		return ""
	}
	if !profileIDRe.MatchString(name) {
		return officialInvalidProfileName(name)
	}
	if reservedProfiles[name] {
		return "Profile name " + pythonStrRepr(name) + " is reserved — it collides with either " +
			"the Hermes installation itself or a common system binary.  Pick a different name."
	}
	return ""
}

func officialInvalidProfileName(name string) string {
	suggestion := suggestProfileName(name)
	return pythonStrRepr(name) + " is not a valid profile name. " + profileNameRule +
		" (for example: " + suggestion + "). Then run `hermes profile create " + suggestion + "`."
}

func suggestProfileName(name string) string {
	candidate := strings.Trim(profileInvalidRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-"), "-_")
	if utf8.RuneCountInString(candidate) > 64 {
		candidate = string([]rune(candidate)[:64])
		candidate = strings.Trim(candidate, "-_")
	}
	if !profileIDRe.MatchString(candidate) {
		return "my-work"
	}
	return candidate
}

func pythonStrRepr(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// dashboardProfilesRoot is official get_default_hermes_root for a custom /
// test HERMES_HOME: the process home itself, or its parent root when the
// process is already <root>/profiles/<name>. It never falls back to the
// real user ~/.hermes.
func dashboardProfilesRoot() string {
	dir := home.Dir()
	if dir == "" {
		return ""
	}
	clean := filepath.Clean(dir)
	if filepath.Base(filepath.Dir(clean)) == "profiles" {
		return filepath.Clean(filepath.Dir(filepath.Dir(clean)))
	}
	return clean
}

func liveProfileHome(canon string) (string, bool) {
	root := dashboardProfilesRoot()
	if root == "" {
		return "", false
	}
	var target string
	if canon == "default" {
		target = root
	} else {
		target = filepath.Join(root, "profiles", canon)
		if filepath.Base(target) != canon || !withinRoot(filepath.Join(root, "profiles"), target) {
			return "", false
		}
		if namedProfileDeleted(root, canon) {
			return "", false
		}
		if !namedProfileIsLive(target, root) {
			return "", false
		}
	}
	if !withinRoot(root, target) {
		return "", false
	}
	return target, true
}

func namedProfileDeleted(root, canon string) bool {
	// Official tombstone: <profiles>/.deleted/<name>. Only inspected under
	// the process root; a missing or unreadable marker is treated as not deleted.
	marker := filepath.Join(root, "profiles", deletedProfiles, canon)
	if !withinRoot(filepath.Join(root, "profiles"), marker) {
		return false
	}
	_, err := os.Lstat(marker)
	return err == nil
}

func namedProfileIsLive(profileHome, root string) bool {
	info, err := os.Lstat(profileHome)
	if err != nil {
		return false
	}
	resolved := profileHome
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := filepath.EvalSymlinks(profileHome)
		if err != nil || !withinRoot(root, link) {
			return false
		}
		resolved = link
		info, err = os.Stat(resolved)
		if err != nil {
			return false
		}
	}
	if !info.IsDir() {
		return false
	}
	for _, marker := range profileIdentityMarkers {
		p := filepath.Join(resolved, marker)
		if !withinRoot(resolved, p) {
			continue
		}
		st, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 || st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func withinRoot(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}

func dashboardStorePath(scope dashboardScope) string {
	return store.DefaultPath(scope.Home)
}
