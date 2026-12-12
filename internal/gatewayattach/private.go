package gatewayattach

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func homeHash(home string) string {
	abs, err := filepath.Abs(expandHomePath(home))
	if err != nil {
		abs = home
	}
	abs = filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	sum := sha256.Sum256([]byte(abs))
	return hex.EncodeToString(sum[:])[:16]
}

func expandHomePath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, strings.TrimPrefix(p, "~/"))
		}
	}
	return p
}

func canonicalHome(home string) (string, error) {
	abs, err := filepath.Abs(expandHomePath(home))
	if err != nil {
		return "", err
	}
	// Match resolve(strict=False) for newly created profiles too.
	resolved, err := filepath.EvalSymlinks(abs)
	for parent := abs; os.IsNotExist(err) && filepath.Dir(parent) != parent; {
		parent = filepath.Dir(parent)
		resolved, err = filepath.EvalSymlinks(parent)
		if err == nil {
			suffix, e := filepath.Rel(parent, abs)
			if e != nil {
				return "", e
			}
			resolved = filepath.Join(resolved, suffix)
		}
	}
	if err != nil {
		resolved = abs
	}
	if runtime.GOOS == "windows" {
		return strings.ToLower(resolved), nil
	}
	return resolved, nil
}

func gatewayProfileHome(home string) (string, error) {
	resolved, err := canonicalHome(home)
	if err != nil {
		return "", err
	}
	return overlayOwnerHome(resolved)
}

// overlayOwnerHome follows a private overlay's gateway.lock symlink to the owner home (posix).
func overlayOwnerHome(home string) (string, error) {
	if runtime.GOOS == "windows" {
		return home, nil
	}
	lock := filepath.Join(home, "gateway.lock")
	if err := privateNode(home, "directory", true); err != nil {
		return home, nil
	}
	info, err := os.Lstat(lock)
	if err != nil {
		return home, nil
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return home, nil
	}
	target, err := filepath.EvalSymlinks(lock)
	if err != nil {
		return home, nil
	}
	if filepath.Base(target) != "gateway.lock" {
		return home, nil
	}
	owner := filepath.Dir(target)
	if err := privateNode(owner, "directory", true); err != nil {
		return home, nil
	}
	if err := privateLock(target); err != nil {
		return home, nil
	}
	return owner, nil
}

func privateNode(path, kind string, home bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	uid := os.Getuid()
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return discoveryErr("unsafe_control_permissions")
	}
	if int(stat.Uid) != uid {
		return discoveryErr("unsafe_control_permissions")
	}
	mode := info.Mode()
	perm := mode.Perm()
	switch kind {
	case "directory":
		if !info.IsDir() {
			return discoveryErr("invalid_control_node")
		}
		if home {
			// Hermes home: no group/other write; mode bits policy like official home_mode_unsafe.
			if perm&0o022 != 0 {
				return discoveryErr("unsafe_control_permissions")
			}
		} else if perm&0o077 != 0 {
			return discoveryErr("unsafe_control_permissions")
		}
	case "socket":
		if mode&os.ModeSocket == 0 {
			return discoveryErr("invalid_control_node")
		}
		if perm&0o077 != 0 {
			return discoveryErr("unsafe_control_permissions")
		}
	case "file":
		if !info.Mode().IsRegular() {
			return discoveryErr("invalid_control_node")
		}
		if perm&0o077 != 0 {
			return discoveryErr("unsafe_control_permissions")
		}
	default:
		return fmt.Errorf("unknown private node kind %q", kind)
	}
	return nil
}

func privateLock(lock string) error {
	err := privateNode(lock, "file", false)
	if err == nil {
		return nil
	}
	de, ok := err.(*DiscoveryError)
	if !ok || de.Reason != "unsafe_control_permissions" {
		return err
	}
	// Narrow same-owner lock to 0600 (official _private_lock).
	if err := os.Chmod(lock, 0o600); err != nil {
		return de
	}
	return privateNode(lock, "file", false)
}

func resolvePrivateSocketPath(home string) (string, error) {
	if err := privateNode(home, "directory", true); err != nil {
		return "", err
	}
	direct := filepath.Join(home, "gateway.sock")
	if _, err := os.Lstat(direct); err == nil {
		if err := privateNode(direct, "socket", false); err != nil {
			de, ok := err.(*DiscoveryError)
			if !ok || de.Reason != "unsafe_control_permissions" {
				return "", err
			}
			p, perr := pointerSocketPath(home)
			if perr != nil {
				return "", err
			}
			return p, nil
		}
		return direct, nil
	}
	return pointerSocketPath(home)
}

func pointerSocketPath(home string) (string, error) {
	pointer := filepath.Join(home, "gateway.sock.path")
	f, err := os.OpenFile(pointer, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || int(sys.Uid) != os.Getuid() || st.Mode().Perm()&0o077 != 0 {
		return "", discoveryErr("unsafe_control_pointer")
	}
	data := make([]byte, 4097)
	n, err := f.Read(data)
	if err != nil && n == 0 {
		return "", err
	}
	if n > 4096 {
		return "", discoveryErr("invalid_control_pointer")
	}
	target := filepath.Clean(strings.TrimSpace(string(data[:n])))
	if !filepath.IsAbs(target) {
		return "", discoveryErr("invalid_control_pointer")
	}
	wantDir := "hermes-gw-" + homeHash(home)
	if filepath.Base(target) != "control.sock" || filepath.Base(filepath.Dir(target)) != wantDir {
		return "", discoveryErr("invalid_control_pointer")
	}
	if err := privateNode(filepath.Dir(target), "directory", false); err != nil {
		return "", err
	}
	if err := privateNode(target, "socket", false); err != nil {
		return "", err
	}
	return target, nil
}
