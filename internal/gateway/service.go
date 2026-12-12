package gateway

import (
	"os"
	"os/exec"
)

const serviceBase = "hermes-gateway"

// ServiceInfo is a read-only view of an installed supervisor unit/plist.
// ProbeService never starts, stops, enables, or dumps service logs.
type ServiceInfo struct {
	Manager   string
	Installed bool
	Running   bool
	Loaded    bool
	PID       int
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
		path := NewSupervisor(false).Path()
		return ServiceInfo{Manager: "launchd", Installed: fileExists(path), UnitPath: path}
	}
	if goOS == "linux" && systemdLikely() {
		path := NewSupervisor(false).Path()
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
