package gatewayattach

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// The lock serializes stale socket checks. Never displace a serving gateway
// or unlink unrelated files, including a node replaced during shutdown.
func listenControl(home string) (net.Listener, func(), error) {
	f, err := reserveControl(home)
	if err != nil {
		return nil, nil, err
	}
	success := false
	defer func() {
		if !success {
			f.Close()
		}
	}()
	sock := filepath.Join(home, "gateway.sock")
	pointer := ""
	if len(sock) > 100 {
		if _, err := os.Lstat(sock); err == nil {
			return nil, nil, errors.New("unexpected direct control node")
		} else if !os.IsNotExist(err) {
			return nil, nil, err
		}
		dir := filepath.Join(os.TempDir(), "hermes-gw-"+homeHash(home))
		if len(filepath.Join(dir, "control.sock")) > 100 {
			dir = filepath.Join("/tmp", "hermes-gw-"+homeHash(home))
		}
		if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return nil, nil, err
		}
		if err = privateNode(dir, "directory", false); err != nil {
			return nil, nil, err
		}
		pointer = filepath.Join(home, "gateway.sock.path")
		sock = filepath.Join(dir, "control.sock")
	}
	// After a crash the previous owner may have left a private pointer.
	// Only reclaim a pointer naming exactly this profile's socket, and
	// only after proving the old listener is gone.
	var stale os.FileInfo
	if pointer != "" {
		if st, err := os.Lstat(pointer); err == nil {
			if err := privateNode(pointer, "file", false); err != nil {
				return nil, nil, err
			}
			if st.Size() > 4096 {
				return nil, nil, errors.New("invalid control pointer")
			}
			data, err := os.ReadFile(pointer)
			if err != nil || strings.TrimSpace(string(data)) != sock {
				return nil, nil, errors.New("unexpected control pointer")
			}
			stale = st
		} else if !os.IsNotExist(err) {
			return nil, nil, err
		}
	}
	if old, err := os.Lstat(sock); err == nil {
		if err = privateNode(sock, "socket", false); err != nil {
			return nil, nil, err
		}
		c, err := net.DialTimeout("unix", sock, 300*time.Millisecond)
		if err == nil {
			c.Close()
			return nil, nil, errors.New("gateway listener already active")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, nil, err
		}
		if current, err := os.Lstat(sock); err != nil || !os.SameFile(old, current) {
			return nil, nil, errors.New("control socket changed")
		}
		if err = os.Remove(sock); err != nil {
			return nil, nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, nil, err
	}
	if stale != nil {
		if current, err := os.Lstat(pointer); err != nil || !os.SameFile(stale, current) {
			return nil, nil, errors.New("control pointer changed")
		}
		if err := os.Remove(pointer); err != nil {
			return nil, nil, err
		}
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		return nil, nil, err
	}
	ln.SetUnlinkOnClose(false)
	info, err := os.Lstat(sock)
	if err != nil {
		ln.Close()
		return nil, nil, err
	}
	var pointerInfo os.FileInfo
	cleanup := func() {
		if st, err := os.Lstat(sock); err == nil && os.SameFile(st, info) {
			_ = os.Remove(sock)
		}
		if pointerInfo != nil {
			if st, err := os.Lstat(pointer); err == nil && os.SameFile(st, pointerInfo) {
				_ = os.Remove(pointer)
			}
			_ = os.Remove(filepath.Dir(sock))
		}
		f.Close()
	}
	if err = os.Chmod(sock, 0600); err != nil {
		ln.Close()
		cleanup()
		return nil, nil, err
	}
	if pointer != "" {
		ptr, e := os.OpenFile(pointer, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			ln.Close()
			cleanup()
			return nil, nil, e
		}
		pointerInfo, e = ptr.Stat()
		if e == nil {
			_, e = fmt.Fprintln(ptr, sock)
		}
		if closeErr := ptr.Close(); e == nil {
			e = closeErr
		}
		if e != nil {
			ln.Close()
			cleanup()
			return nil, nil, e
		}
	}
	success = true
	return ln, cleanup, nil
}

// reserveControl is the single reservation shared by startup and offline
// dashboard edits. A running owner always retains the exclusive lock.
func reserveControl(home string) (*os.File, error) {
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	if err := privateNode(home, "directory", true); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(home, "gateway.lock")
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			f.Close()
		}
	}()
	if err := privateNode(lockPath, "file", false); err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, fmt.Errorf("gateway already owned: %w", err)
	}
	success = true
	return f, nil
}
