package tools

import (
	"os"
	"path/filepath"
	"strings"
)

const didSuffix = " (Defense-in-depth — not a security boundary; the terminal tool can still bypass.)"

var blockedDevicePaths = map[string]bool{
	"/dev/zero": true, "/dev/random": true, "/dev/urandom": true, "/dev/full": true,
	"/dev/stdin": true, "/dev/tty": true, "/dev/console": true,
	"/dev/stdout": true, "/dev/stderr": true,
	"/dev/fd/0": true, "/dev/fd/1": true, "/dev/fd/2": true,
}

var blockedProcSuffixes = []string{
	"/fd/0", "/fd/1", "/fd/2",
	"/environ", "/cmdline", "/maps", "/smaps", "/smaps_rollup", "/numa_maps",
	"/mem", "/auxv", "/pagemap",
}

var projectEnvBasenames = map[string]bool{
	".env": true, ".env.local": true, ".env.development": true, ".env.production": true,
	".env.test": true, ".env.staging": true, ".envrc": true,
}

func projectEnvBasename(name string) bool {
	return projectEnvBasenames[nameKey(name)]
}

func isBlockedDevicePath(path string) bool {
	normalized := filepath.Clean(path)
	if blockedDevicePaths[normalized] {
		return true
	}
	if strings.HasPrefix(normalized, "/proc/") {
		for _, suf := range blockedProcSuffixes {
			if strings.HasSuffix(normalized, suf) {
				return true
			}
		}
	}
	return false
}

func getReadBlockError(raw, resolved string, env Env) string {
	if isNTNamespacePath(raw) {
		return ntNamespaceError(raw, "Read")
	}
	candidates := []string{raw, resolved, filepath.Clean(expandPath(raw, env.Cwd, env.Home))}
	for _, p := range uniqueNonEmpty(candidates) {
		if isBlockedDevicePath(p) || isBlockedDevicePath(mustReal(p)) {
			return "Access denied: " + raw + " is a device or process file: reading it can hang or leak process state " +
				"(environment, command line, memory layout)." + didSuffix
		}
	}
	path := resolved
	if path == "" {
		path = expandPath(raw, env.Cwd, env.Home)
	}
	base := filepath.Base(path)
	if projectEnvBasename(base) {
		return "Access denied: " + raw + " is a secret-bearing environment file and cannot be read to prevent credential " +
			"leakage. If you need to check the file structure, read .env.example instead." + didSuffix
	}
	for _, h := range hermesHomes(env) {
		hub := mustReal(filepath.Join(h, "skills", ".hub"))
		if pathUnder(path, hub) {
			return "Access denied: " + raw + " is an internal Hermes cache file and cannot be read directly to prevent " +
				"prompt injection. Use the skills_list or skill_view tools instead."
		}
		for _, f := range hermesCredFiles {
			if denyKey(path) == denyKey(mustReal(filepath.Join(h, filepath.FromSlash(f)))) {
				return "Access denied: " + raw + " is a Hermes credential store and cannot be read directly. Provider tools " +
					"consume these credentials through internal channels." + didSuffix
			}
		}
		// Control files that are read-denied (auth.json, webhook, etc.)
		for _, f := range []string{"auth.json", "auth.json.corrupt", "auth.lock", "webhook_subscriptions.json"} {
			if denyKey(path) == denyKey(mustReal(filepath.Join(h, f))) {
				return "Access denied: " + raw + " is a Hermes credential store and cannot be read directly. Provider tools " +
					"consume these credentials through internal channels." + didSuffix
			}
		}
		for _, sub := range []string{"mcp-tokens", "browser-profile", "vault", "webapp",
			"pairing", "platforms/pairing", "whatsapp/session", "platforms/whatsapp/session",
			"matrix/store", "platforms/matrix/store"} {
			root := mustReal(filepath.Join(h, filepath.FromSlash(sub)))
			if pathUnder(path, root) {
				if denyKey(path) == denyKey(root) {
					return dirReadDeny(raw, sub)
				}
				return fileReadDeny(raw, sub)
			}
		}
	}
	return ""
}

func dirReadDeny(raw, sub string) string {
	switch sub {
	case "mcp-tokens":
		return "Access denied: " + raw + " is the Hermes MCP token directory and cannot be read directly." + didSuffix
	case "browser-profile":
		return "Access denied: " + raw + " is the Hermes real-profile browser snapshot directory (copied cookies/logins) and cannot be read directly." + didSuffix
	case "vault":
		return "Access denied: " + raw + " is the Hermes credential vault directory and cannot be read directly (secrets are filled server-side by browser_vault)." + didSuffix
	default:
		return "Access denied: " + raw + " is a Hermes credential store directory and cannot be read directly." + didSuffix
	}
}

func fileReadDeny(raw, sub string) string {
	switch sub {
	case "mcp-tokens":
		return "Access denied: " + raw + " is a Hermes MCP token file and cannot be read directly." + didSuffix
	case "browser-profile":
		return "Access denied: " + raw + " is inside the Hermes real-profile browser snapshot (copied cookies/logins) and cannot be read directly." + didSuffix
	case "vault":
		return "Access denied: " + raw + " is inside the Hermes credential vault (encrypted secrets + local key) and cannot be read directly (browser_vault resolves them server-side)." + didSuffix
	default:
		return "Access denied: " + raw + " is inside a Hermes credential store and cannot be read directly." + didSuffix
	}
}

func specialFileKind(path string) string {
	st, err := os.Lstat(path)
	if err != nil {
		return ""
	}
	m := st.Mode()
	switch {
	case m&os.ModeNamedPipe != 0:
		return "a FIFO"
	case m&os.ModeSocket != 0:
		return "a socket"
	case m&os.ModeDevice != 0:
		return "a device file"
	}
	return ""
}
