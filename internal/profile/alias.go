package profile

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

//go:embed data/profile_channels.json
var profileChannelsJSON []byte

var aliasTables struct {
	ReservedNames       []string `json:"reserved_names"`
	HermesSubcommands   []string `json:"hermes_subcommands"`
	MemoryProviderNames []string `json:"memory_provider_names"`
}

func init() { _ = json.Unmarshal(profileChannelsJSON, &aliasTables) }

func wrapperDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "bin")
}

func writeAlias(name string) (path string, collision string, err error) {
	collision = checkAliasCollision(name)
	if collision != "" {
		return "", collision, nil
	}
	canon, _ := home.NormalizeProfileName(name)
	return createWrapperScript(canon, canon)
}

func HasAlias(name string) bool {
	if !home.ProfileIDRe.MatchString(name) {
		return false
	}
	path := filepath.Join(wrapperDir(), name)
	st, e := os.Lstat(path)
	return e == nil && st.Mode().IsRegular() && isOurWrapper(path)
}

// EnsureAlias leaves a pre-existing local command alone.
func EnsureAlias(name string) {
	if _, e := home.CanonValid(name); e == nil && name != "default" && !exists(filepath.Join(wrapperDir(), name)) {
		_, _, _ = writeAlias(name)
	}
}

func checkAliasCollision(name string) string {
	canon, err := home.NormalizeProfileName(name)
	if err != nil {
		return err.Error()
	}
	if !home.ProfileIDRe.MatchString(canon) {
		return fmt.Sprintf("Invalid alias name '%s'. Use lowercase letters, numbers, '-' or '_', starting with a letter or number, up to 64 characters.", canon)
	}
	if strIn(canon, aliasTables.ReservedNames) {
		return fmt.Sprintf("'%s' is a reserved name", canon)
	}
	if strIn(canon, aliasTables.HermesSubcommands) {
		return fmt.Sprintf("'%s' conflicts with a hermes subcommand", canon)
	}
	if strIn(canon, aliasTables.MemoryProviderNames) {
		return fmt.Sprintf("'%s' conflicts with the `hermes %s` memory provider command", canon, canon)
	}
	if found, err := exec.LookPath(canon); err == nil {
		expected := filepath.Join(wrapperDir(), canon)
		if found == expected && isOurWrapper(expected) {
			return ""
		}
		return fmt.Sprintf("'%s' conflicts with an existing command (%s)", canon, found)
	}
	return ""
}

func strIn(s string, list []string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func isOurWrapper(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8192*4)
	n, _ := f.Read(buf)
	s := strings.TrimPrefix(string(buf[:n]), "\ufeff")
	if r := []rune(s); len(r) > 8192 {
		s = string(r[:8192])
	}
	return strings.Contains(s, "hermes -p")
}

func createWrapperScript(canon, target string) (string, string, error) {
	wd := wrapperDir()
	if err := os.MkdirAll(wd, 0o777); err != nil {
		return "", "", err
	}
	wp := filepath.Join(wd, canon)
	if st, e := os.Lstat(wp); e == nil && (!st.Mode().IsRegular() || !isOurWrapper(wp)) {
		return "", "", fmt.Errorf("alias path is already in use")
	}
	exe := "hermes"
	if p, err := exec.LookPath("hermes"); err == nil {
		exe = p
	}
	body := "#!/bin/sh\nexec " + shQuote(exe) + " -p " + target + " \"$@\"\n"
	if err := os.WriteFile(wp, []byte(body), 0o666); err != nil {
		return "", "", err
	}
	if st, err := os.Stat(wp); err == nil {
		_ = os.Chmod(wp, st.Mode().Perm()|0o111)
	}
	return wp, "", nil
}

func shQuote(s string) string {
	if s == "" {
		return "''"
	}
	ok := true
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%+=:,./-_", r)) {
			ok = false
			break
		}
	}
	if ok {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func wrapperDirInPATH() bool {
	wd := wrapperDir()
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if d == wd {
			return true
		}
	}
	return false
}
