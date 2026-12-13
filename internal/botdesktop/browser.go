package botdesktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
)

const sharedBrowserCacheBytes = 256 * 1024 * 1024

func browserStringSetting(home, key string) string {
	cfg, err := config.Load(filepath.Join(home, "config.yaml"))
	if err != nil {
		return ""
	}
	value, _ := config.GetNested(cfg, []string{"browser", key})
	text, _ := value.(string)
	return strings.TrimSpace(text)
}

// BrowserProfileDir is the persistent cookie jar shared by the dock Browser
// and the agent's Chromium for this profile.
func BrowserProfileDir(home string) string {
	if pinned := browserStringSetting(home, "user_data_dir"); pinned != "" {
		return resolveBrowserPath(home, pinned)
	}
	return filepath.Join(ProfileKey(home), "bot-desktop", "browser-profile")
}

// ProfileKey keeps BrowserProfileDir callable from the browser package without
// a package import cycle.
func ProfileKey(home string) string {
	if strings.TrimSpace(home) == "" {
		if hermesHome := strings.TrimSpace(os.Getenv("HERMES_HOME")); hermesHome != "" {
			home = hermesHome
		} else if userHome, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(userHome, ".hermes")
		}
	}
	if absolute, err := filepath.Abs(strings.TrimSpace(home)); err == nil {
		home = absolute
	}
	return filepath.Clean(home)
}

func resolveBrowserPath(home, path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if userHome, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(userHome, strings.TrimPrefix(path, "~"))
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(home, path)
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	return filepath.Clean(path)
}

// BrowserExecutable chooses the same configured or system Chromium for the
// dock icon and agent launches. The dock requires a visible full browser.
func BrowserExecutable(home string) string {
	configured := browserStringSetting(home, "executable_path")
	if configured != "" {
		configured = resolveBrowserPath(home, configured)
		if info, err := os.Stat(configured); err == nil && !info.IsDir() && !strings.Contains(strings.ToLower(filepath.Base(configured)), "headless") {
			return configured
		}
	}
	var names []string
	switch runtime.GOOS {
	case "darwin":
		for _, path := range []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		} {
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path
			}
		}
	case "windows":
		for _, name := range []string{"chrome", "chromium", "brave", "msedge"} {
			names = append(names, name+".exe")
		}
	default:
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
			names = append(names, name)
		}
	}
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

// BrowserDockArgv is the one command both the dock icon and agent use.
func BrowserDockArgv(executable, profile string) []string {
	return []string{
		executable,
		"--user-data-dir=" + profile,
		"--remote-debugging-port=0",
		"--no-first-run",
		"--no-default-browser-check",
		"--test-type",
		fmt.Sprintf("--disk-cache-size=%d", sharedBrowserCacheBytes),
	}
}

// BrowserDockExecLine quotes each Desktop Entry Exec argument once.
func BrowserDockExecLine(executable, profile string) string {
	args := BrowserDockArgv(executable, profile)
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		var out strings.Builder
		out.WriteByte('"')
		for _, char := range arg {
			if char == '"' || char == '`' || char == '$' || char == '\\' {
				out.WriteByte('\\')
			}
			out.WriteRune(char)
		}
		out.WriteByte('"')
		quoted = append(quoted, strings.ReplaceAll(out.String(), `\`, `\\`))
	}
	return "Exec=" + strings.Join(quoted, " ")
}

// DockBrowser supplies the executable and quoted Exec line consumed by the
// pinned shell launcher's Browser dock icon.
func DockBrowser(home string) (string, string) {
	executable := BrowserExecutable(home)
	if executable == "" {
		return "", ""
	}
	return executable, BrowserDockExecLine(executable, BrowserProfileDir(home))
}
