package home

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var ProfileIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

var reservedNames = map[string]bool{"hermes": true, "default": true, "test": true, "tmp": true, "root": true, "sudo": true}

var profileMarkers = []string{"config.yaml", ".env", "SOUL.md", "profile.yaml", "auth.json", "state.db"}

const profileNameRule = "Use lowercase letters, numbers, '-' or '_', starting with a letter or number, up to 64 characters"

func suggestProfileName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if unicode.IsSpace(r) || !unicode.IsPrint(r) || true {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-_")
	// collapse dashes produced from punctuation — Python re.sub(r'[^a-z0-9_-]+', '-', ...) already collapses runs? + means one or more, replaced by a single dash.
	// Our loop writes a dash per char; collapse:
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	if len(s) > 64 {
		s = s[:64]
	}
	s = strings.Trim(s, "-_")
	if ProfileIDRe.MatchString(s) {
		return s
	}
	return "my-work"
}

// InvalidProfileNameError is _invalid_profile_name_error (without the ValueError wrapper).
func InvalidProfileNameError(name string) string {
	sug := suggestProfileName(name)
	return fmt.Sprintf("%s is not a valid profile name. %s (for example: %s). Then run `hermes profile create %s`.", pyQuote(name), profileNameRule, sug, sug)
}

// NormalizeProfileName is profiles.normalize_profile_name (string input only).
func NormalizeProfileName(name string) (string, error) {
	stripped := strings.TrimSpace(name)
	if stripped == "" {
		return "", fmt.Errorf("profile name cannot be empty")
	}
	if strings.EqualFold(stripped, "default") {
		return "default", nil
	}
	return strings.ToLower(stripped), nil
}

func ValidateProfileName(canon string) error {
	if canon == "default" {
		return nil
	}
	if !ProfileIDRe.MatchString(canon) {
		return fmt.Errorf("%s", InvalidProfileNameError(canon))
	}
	if reservedNames[canon] {
		return fmt.Errorf("Profile name %s is reserved — it collides with either the Hermes installation itself or a common system binary.  Pick a different name.", pyQuote(canon))
	}
	return nil
}

// CanonValid is _canon_valid.
func CanonValid(name string) (string, error) {
	canon, err := NormalizeProfileName(name)
	if err != nil {
		return "", err
	}
	if err := ValidateProfileName(canon); err != nil {
		return "", err
	}
	return canon, nil
}

func namedProfileHasIdentity(dir string) bool {
	for _, m := range profileMarkers {
		p := filepath.Join(dir, m)
		if st, err := os.Lstat(p); err == nil && (st.Mode()&os.ModeSymlink != 0 || st.Mode().IsRegular()) {
			return true
		}
	}
	return false
}

func tombstonePath(profileHome string) string {
	return filepath.Join(filepath.Dir(profileHome), ".deleted", filepath.Base(profileHome))
}

// NamedProfileIsLive is hermes_constants.named_profile_is_live.
func NamedProfileIsLive(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	if !namedProfileHasIdentity(dir) {
		return false
	}
	if _, err := os.Stat(tombstonePath(dir)); err == nil {
		return false
	}
	return true
}

// RootForEnvHome is profile_root_for_env_home.
func RootForEnvHome(envHome, defaultRoot string) string {
	envHome = strings.TrimSpace(envHome)
	if envHome == "" {
		return defaultRoot
	}
	if filepath.Base(filepath.Dir(envHome)) == "profiles" {
		return filepath.Dir(filepath.Dir(envHome))
	}
	return envHome
}

// DefaultRoot is get_default_hermes_root: HERMES_HOME (expanded) if set (profile-shaped → grandparent), else ~/.hermes.
func DefaultRoot() string {
	return RootForEnvHome(os.Getenv("HERMES_HOME"), defaultNativeHome())
}

func defaultNativeHome() string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		h = os.Getenv("HOME")
	}
	return filepath.Join(h, ".hermes"+os.Getenv("HERMES_DATA_DIR_SUFFIX"))
}

// ResolveProfileEnv is resolve_profile_env.
func ResolveProfileEnv(name string) (string, error) {
	canon, err := CanonValid(name)
	if err != nil {
		return "", err
	}
	root := RootForEnvHome(os.Getenv("HERMES_HOME"), defaultNativeHome())
	if canon == "default" {
		return root, nil
	}
	dir := filepath.Join(root, "profiles", canon)
	if !NamedProfileIsLive(dir) {
		return "", fmt.Errorf("Profile '%s' does not exist. Create it with: hermes profile create %s", canon, canon)
	}
	return dir, nil
}

// IsProfileShaped reports whether path's immediate parent is named "profiles".
func IsProfileShaped(path string) bool {
	return filepath.Base(filepath.Dir(path)) == "profiles"
}

// ReadActiveProfile reads <root>/active_profile (trimmed). Empty if missing.
func ReadActiveProfile(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "active_profile"))
	if err != nil {
		return ""
	}
	// utf-8-sig: strip BOM
	s := strings.TrimPrefix(string(b), "\ufeff")
	return strings.TrimSpace(s)
}

func pyQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
}

// NamedProfileDeleteIncomplete is hermes_constants.named_profile_delete_incomplete.
func NamedProfileDeleteIncomplete(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	if _, err := os.Stat(tombstonePath(dir)); err != nil {
		return false
	}
	if namedProfileHasIdentity(dir) {
		return true
	}
	raw, err := os.ReadFile(tombstonePath(dir))
	if err != nil {
		return true
	}
	return strings.TrimSpace(string(raw)) != "deleted"
}
