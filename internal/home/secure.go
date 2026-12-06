package home

import (
	"os"
	"path/filepath"
	"strings"
)

// Managed is hermes_constants.get_managed_system() is not None for home h: HERMES_MANAGED
// or a .managed marker file.
func Managed(h string) bool {
	if strings.TrimSpace(os.Getenv("HERMES_MANAGED")) != "" {
		return true
	}
	_, err := os.Stat(filepath.Join(h, ".managed"))
	return err == nil
}

// ChmodSkipped is hermes_constants._container_or_chmod_skipped: operator overrides plus
// hermes_platform.host.runtime._detect_container.
func ChmodSkipped() bool {
	if os.Getenv("HERMES_CONTAINER") != "" || os.Getenv("HERMES_SKIP_CHMOD") != "" {
		return true
	}
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return true
	}
	if b, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		for _, m := range []string{"docker", "podman", "/lxc/", "kubepods", "containerd", "crio"} {
			if strings.Contains(string(b), m) {
				return true
			}
		}
	}
	if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) >= 5 && f[4] == "/" {
				for _, m := range []string{"kubepods", "containerd", "crio"} {
					if strings.Contains(line, m) {
						return true
					}
				}
			}
		}
	}
	return false
}

// SecureFile is hermes_cli.config._secure_file: chmod 0600 unless managed or in a container.
func SecureFile(p string) {
	if Managed(Dir()) || ChmodSkipped() {
		return
	}
	if _, err := os.Stat(p); err == nil {
		os.Chmod(p, 0o600)
	}
}
