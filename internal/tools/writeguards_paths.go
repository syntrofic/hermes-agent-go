package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

func denyKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

func nameKey(s string) string {
	s = strings.ReplaceAll(s, "\u017f", "s")
	s = strings.ReplaceAll(s, "ß", "ss")
	s = strings.ReplaceAll(s, "ẞ", "ss")
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func isNTNamespacePath(path string) bool {
	s := strings.ReplaceAll(path, "/", "\\")
	if strings.HasPrefix(s, "\\??\\") || strings.HasPrefix(s, "\\\\.\\") {
		return true
	}
	if strings.HasPrefix(s, "\\\\?\\") {
		rest := strings.ToUpper(s[4:])
		return strings.HasPrefix(rest, "UNC\\") || strings.HasPrefix(rest, "GLOBALROOT\\")
	}
	return false
}

func ntNamespaceError(path, verb string) string {
	return verb + " denied: '" + path + "' uses a Windows NT/device namespace prefix " +
		"(\\??\\, \\\\.\\, \\\\?\\UNC\\, or GLOBALROOT). These paths bypass " +
		"normal path normalization and can trigger outbound SMB " +
		"authentication (NTLM credential leak) merely by being resolved. " +
		"Use a normal absolute path instead."
}

var (
	sensitivePrefixes = []string{
		"/etc/", "/boot/", "/usr/lib/systemd/",
		"/private/etc/", "/private/var/db/", "/private/var/root/",
	}
	sensitiveExact = map[string]bool{
		"/var/run/docker.sock": true,
		"/run/docker.sock":     true,
	}
	homeCredentialFiles = []string{".netrc", "_netrc", ".pgpass", ".npmrc", ".pypirc", ".git-credentials"}
	homeCredentialDirs  = []string{".ssh", ".aws", ".gnupg", ".kube", ".docker", ".azure", ".config/gh", ".config/gcloud"}
	sshDeniedLeaves     = []string{"authorized_keys", "id_rsa", "id_ed25519"}
	hermesCredFiles     = []string{
		".env", ".op.env", ".anthropic_oauth.json",
		"auth/google_oauth.json",
		"google_token.json", "google_client_secret.json", "google_oauth_pending.json",
		"bws_cache.json", "bws_cache.enc.json", "op_cache.json", "photon-sidecar.json",
		"cache/bws_cache.json", "cache/bws_cache.enc.json", "cache/op_cache.json", "runtime/photon-sidecar.json",
	}
	hermesProtectedSubpaths = []string{
		"state.db", "sessions", "browser-profile", "webapp",
		"mcp-tokens", "vault", "pairing", "platforms/pairing",
		"whatsapp/session", "platforms/whatsapp/session",
		"matrix/store", "platforms/matrix/store",
		"backend_migration",
	}
	protectedInstructionNames = []string{"agents.md", "claude.md", "soul.md", ".cursorrules"}
	shellRCFiles              = []string{".bashrc", ".zshrc", ".profile", ".bash_profile", ".zprofile"}
)

func mustReal(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

func resolveExistingOrJoin(path string) string {
	if real, err := resolvePotentialPath(path); err == nil {
		return real
	}
	return path
}

// Resolve existing ancestors before appending the missing components.
// A dangling symlink or an inaccessible path must never count as missing.
func resolvePotentialPath(path string) (string, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	suffix := ""
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(real, suffix), nil
		}
		if !os.IsNotExist(err) || filepath.Dir(p) == p {
			return "", err
		}
		if _, statErr := os.Lstat(p); !os.IsNotExist(statErr) {
			return "", err
		}
		suffix = filepath.Join(filepath.Base(p), suffix)
		p = filepath.Dir(p)
	}
}

func pathUnder(path, root string) bool {
	path, root = denyKey(path), denyKey(root)
	if path == root {
		return true
	}
	sep := string(os.PathSeparator)
	if !strings.HasSuffix(root, sep) {
		root += sep
	}
	return strings.HasPrefix(path, root)
}

func sameExistingFile(a, b string) bool {
	sa, ea := os.Stat(a)
	sb, eb := os.Stat(b)
	if ea != nil || eb != nil {
		return false
	}
	return os.SameFile(sa, sb)
}

func hermesHomes(env Env) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		real := mustReal(p)
		if seen[real] {
			return
		}
		seen[real] = true
		out = append(out, real)
	}
	add(env.HermesHome)
	if env.HermesHome != "" && filepath.Base(filepath.Dir(env.HermesHome)) == "profiles" {
		add(filepath.Dir(filepath.Dir(env.HermesHome)))
	}
	home := env.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home != "" {
		add(filepath.Join(home, ".hermes"))
	}
	return out
}

func guardHomes(env Env) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		real := mustReal(p)
		if seen[real] {
			return
		}
		seen[real] = true
		out = append(out, real)
	}
	home := env.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	add(home)
	for _, h := range hermesHomes(env) {
		add(h)
	}
	return out
}

func hermesConfigPaths(env Env) []string {
	var out []string
	for _, h := range hermesHomes(env) {
		out = append(out, mustReal(filepath.Join(h, "config.yaml")))
	}
	return out
}

func getSafeWriteRoots() []string {
	raw := os.Getenv("HERMES_WRITE_SAFE_ROOT")
	if raw == "" {
		return nil
	}
	var roots []string
	for _, p := range strings.Split(raw, string(os.PathListSeparator)) {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "~") {
			home, _ := os.UserHomeDir()
			p = expandPath(p, "", home)
		}
		roots = append(roots, resolveExistingOrJoin(p))
	}
	for i := 1; i < len(roots); i++ {
		for j := i; j > 0 && roots[j] < roots[j-1]; j-- {
			roots[j], roots[j-1] = roots[j-1], roots[j]
		}
	}
	return roots
}

func writeDeniedExact(home string) []string {
	var paths []string
	for _, leaf := range sshDeniedLeaves {
		paths = append(paths, mustReal(filepath.Join(home, ".ssh", leaf)))
	}
	for _, name := range homeCredentialFiles {
		paths = append(paths, mustReal(filepath.Join(home, name)))
	}
	paths = append(paths, "/etc/sudoers", "/etc/passwd", "/etc/shadow")
	return paths
}

func writeDeniedPrefixes(home string) []string {
	var paths []string
	for _, d := range homeCredentialDirs {
		paths = append(paths, mustReal(filepath.Join(home, filepath.FromSlash(d)))+string(os.PathSeparator))
	}
	paths = append(paths, mustReal("/etc/sudoers.d")+string(os.PathSeparator))
	paths = append(paths, mustReal("/etc/systemd")+string(os.PathSeparator))
	return paths
}

func hermesCredentialExact(env Env) []string {
	var paths []string
	for _, base := range hermesHomes(env) {
		for _, f := range hermesCredFiles {
			paths = append(paths, mustReal(filepath.Join(base, filepath.FromSlash(f))))
		}
	}
	return paths
}

func classifyWriteDenial(resolved string, env Env) string {
	if isNTNamespacePath(resolved) {
		return "nt_namespace"
	}
	key := denyKey(resolved)
	for _, home := range guardHomes(env) {
		if key == denyKey(mustReal(filepath.Join(home, ".ssh", "config"))) {
			continue
		}
		for _, p := range writeDeniedExact(home) {
			if key == denyKey(p) {
				return "credential"
			}
		}
		for _, pre := range writeDeniedPrefixes(home) {
			if strings.HasPrefix(key, denyKey(pre)) {
				return "credential"
			}
		}
	}
	for _, p := range hermesCredentialExact(env) {
		if key == denyKey(p) {
			return "credential"
		}
	}
	for _, base := range hermesHomes(env) {
		for _, sub := range hermesProtectedSubpaths {
			if pathUnder(resolved, mustReal(filepath.Join(base, filepath.FromSlash(sub)))) {
				return "credential"
			}
		}
	}
	if roots := getSafeWriteRoots(); len(roots) > 0 {
		target, err := resolvePotentialPath(resolved)
		if err != nil {
			return "safe_root"
		}
		ok := false
		for _, r := range roots {
			if pathUnder(target, r) {
				ok = true
				break
			}
		}
		if !ok {
			return "safe_root"
		}
	}
	return ""
}

func getWriteDeniedError(resolved, expanded string, env Env) string {
	for _, c := range []string{resolved, filepath.Clean(expanded)} {
		if c == "" {
			continue
		}
		if isNTNamespacePath(c) {
			return ntNamespaceError(c, "Write")
		}
		switch classifyWriteDenial(c, env) {
		case "safe_root":
			roots := strings.Join(getSafeWriteRoots(), string(os.PathListSeparator))
			return "Write denied: '" + c + "' is outside HERMES_WRITE_SAFE_ROOT " +
				"(" + roots + "). Unset the variable or add this path's directory prefix."
		case "credential":
			return "Write denied: '" + c + "' is a protected system/credential file."
		}
	}
	return ""
}

func uniqueNonEmpty(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
