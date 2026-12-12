package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func init() {
	Register("browser", func(c *Ctx) int { return platformHelp(c, 2, "browser") })
	Register("browser close-profile", cmdBrowserClose)
}

func platformHelp(c *Ctx, code int, path ...string) int {
	p, err := Root()
	if err != nil {
		return authFailure(c, err)
	}
	for _, name := range path {
		found := false
		for _, action := range p.Actions {
			if action.Kind == "_SubParsersAction" {
				if child := action.Subparser(name); child != nil {
					p = child
					found = true
					break
				}
			}
		}
		if !found {
			return 1
		}
	}
	fmt.Fprint(c.Stdout, p.FormatHelp())
	return code
}

type browserKind struct {
	dir, linuxDir, macID, linuxID string
	executables                   []string
}

var chromiumApps = map[string]browserKind{
	"chrome":       {"Google/Chrome", "google-chrome", "com.google.chrome", "google-chrome.desktop", []string{"Google Chrome", "chrome", "google-chrome", "google-chrome-stable"}},
	"edge":         {"Microsoft Edge", "microsoft-edge", "com.microsoft.edgemac", "microsoft-edge.desktop", []string{"Microsoft Edge", "msedge", "microsoft-edge", "microsoft-edge-stable"}},
	"chromium":     {"Chromium", "chromium", "org.chromium.chromium", "chromium.desktop", []string{"Chromium", "chromium", "chromium-browser"}},
	"brave":        {"BraveSoftware/Brave-Browser", "BraveSoftware/Brave-Browser", "com.brave.browser", "brave-browser.desktop", []string{"Brave Browser", "brave", "brave-browser"}},
	"brave-origin": {"BraveSoftware/Brave-Origin", "BraveSoftware/Brave-Origin", "com.brave.browser.origin", "brave-origin.desktop", []string{"Brave Origin", "brave-origin"}},
}

var browserDefault = detectChromiumBrowser
var browserCloseOwner = closeChromiumOwner

func detectChromiumBrowser() string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "/usr/bin/defaults", "read", "com.apple.LaunchServices/com.apple.launchservices.secure", "LSHandlers")
	case "linux":
		cmd = exec.CommandContext(ctx, "xdg-settings", "get", "default-web-browser")
	default:
		return ""
	}
	data, err := cmd.Output()
	if err != nil {
		return ""
	}
	s := strings.ToLower(strings.TrimSpace(string(data)))
	if runtime.GOOS == "darwin" {
		for _, block := range regexp.MustCompile(`\{[^{}]*\}`).FindAllString(s, -1) {
			if !regexp.MustCompile(`lshandlerurlscheme\s*=\s*"?https"?;`).MatchString(block) {
				continue
			}
			m := regexp.MustCompile(`lshandlerroleall\s*=\s*"?([a-z0-9.-]+)"?;`).FindStringSubmatch(block)
			if len(m) == 2 {
				for key, kind := range chromiumApps {
					if m[1] == kind.macID {
						return key
					}
				}
			}
		}
	} else {
		for key, kind := range chromiumApps {
			if kind.linuxID == s {
				return key
			}
		}
	}
	return ""
}

func cmdBrowserClose(c *Ctx) int {
	name := strArg(c, "browser")
	if name == "" {
		name = browserDefault()
	}
	if name == "" {
		fmt.Fprintln(c.Stderr, "✗ No supported Chromium default browser detected.")
		return 1
	}
	kind, ok := chromiumApps[name]
	if !ok {
		fmt.Fprintf(c.Stderr, "✗ Could not resolve the %s profile directory.\n", peerDisplay(name))
		return 1
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return authFailure(c, err)
	}
	dir := filepath.Join(h, "Library", "Application Support", kind.dir)
	if runtime.GOOS == "linux" {
		base := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(base) {
			base = filepath.Join(h, ".config")
		}
		dir = filepath.Join(base, kind.linuxDir)
	}
	ok, msg := browserCloseOwner(dir, kind)
	if ok {
		fmt.Fprintln(c.Stdout, "✓ "+msg)
		return 0
	}
	fmt.Fprintln(c.Stderr, "✗ "+msg)
	return 1
}

// Only a local Chromium SingletonLock plus a matching owned browser executable
// identifies the profile holder. Never stop processes just by binary name.
func closeChromiumOwner(dir string, kind browserKind) (bool, string) {
	const missing = "no matching browser process found holding the profile."
	lock := filepath.Join(dir, "SingletonLock")
	owner, err := os.Readlink(lock)
	if err != nil {
		return false, missing
	}
	host, err := os.Hostname()
	if err != nil || host == "" || !strings.HasPrefix(owner, host+"-") {
		return false, missing
	}
	id, err := strconv.Atoi(strings.TrimPrefix(owner, host+"-"))
	if err != nil || id <= 1 || !slices.Contains(proc.PeerPIDs(), id) {
		return false, missing
	}
	start, err := proc.ProcessStartTime(id)
	if err != nil {
		return false, missing
	}
	args := proc.ProcessArgv(id)
	if len(args) == 0 || !slices.Contains(kind.executables, filepath.Base(args[0])) {
		return false, missing
	}
	for _, arg := range args[1:] {
		if strings.HasPrefix(arg, "--type=") {
			return false, missing
		}
		if profile, ok := strings.CutPrefix(arg, "--user-data-dir="); ok && filepath.Clean(profile) != filepath.Clean(dir) {
			return false, missing
		}
	}
	process, err := os.FindProcess(id)
	if err != nil {
		return false, missing
	}
	defer process.Release()
	now, err := proc.ProcessStartTime(id)
	current, _ := os.Readlink(lock)
	if err != nil || now != start || current != owner {
		return false, missing
	}
	if err := process.Signal(syscall.SIGTERM); err != nil {
		return false, "could not close the browser process."
	}
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(150 * time.Millisecond) {
		if _, err := os.Lstat(lock); os.IsNotExist(err) {
			return true, "closed the browser and the profile lock released."
		}
	}
	return false, "the browser profile is still locked. Close the browser and retry."
}
