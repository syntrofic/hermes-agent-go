package gateway

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const serviceBase = "hermes-gateway"

// ServiceInfo is a read-only view of an installed supervisor unit/plist.
// ProbeService never starts, stops, enables, or dumps service logs.
type ServiceInfo struct {
	Manager   string
	Installed bool
	Running   bool // always false in this slice: we do not call systemctl/launchctl
	UnitPath  string
}

// ProbeService inspects unit/plist paths only. It does not invoke
// systemctl/launchctl/journalctl and does not treat a missing binary as a
// reason to install anything.
func ProbeService() ServiceInfo {
	kind := HostKind()
	if kind == "termux" {
		return ServiceInfo{Manager: "Termux / manual process"}
	}
	if kind == "windows" {
		return ServiceInfo{Manager: "manual process"}
	}
	if goOS == "darwin" {
		path := launchdPlistPath()
		return ServiceInfo{Manager: "launchd", Installed: fileExists(path), UnitPath: path}
	}
	if goOS == "linux" && systemdLikely() {
		path := userSystemdUnitPath()
		return ServiceInfo{Manager: "systemd (user)", Installed: fileExists(path), UnitPath: path}
	}
	return ServiceInfo{Manager: "manual process"}
}

func systemdLikely() bool {
	if HostKind() == "wsl" {
		// Official also requires operational systemd on WSL; we do not start it.
		_, err := os.Stat("/run/systemd/system")
		return err == nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	return true
}

func userSystemdUnitPath() string {
	name := serviceUnitName() + ".service"
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "systemd", "user", name)
	}
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		h = os.Getenv("HOME")
	}
	return filepath.Join(h, ".config", "systemd", "user", name)
}

func launchdPlistPath() string {
	// Official get_launchd_plist_path lives under the account LaunchAgents dir.
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		h = os.Getenv("HOME")
	}
	return filepath.Join(h, "Library", "LaunchAgents", "ai.hermes.gateway.plist")
}

func serviceUnitName() string {
	name := ActiveProfileName()
	if name == "" || name == "default" {
		return serviceBase
	}
	return serviceBase + "-" + name
}
