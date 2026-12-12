//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

func sharedRecoveryFS(a, b string) (bool, error) {
	var left, right unix.Stat_t
	if err := unix.Stat(a, &left); err != nil {
		return false, err
	}
	if err := unix.Stat(b, &right); err != nil {
		return false, err
	}
	return left.Dev == right.Dev, nil
}

func lockRecoveryHome(home string) (*os.File, error) {
	path := filepath.Join(home, "gateway.lock")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("gateway lock must be a regular file")
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("a gateway owns this profile; stop it before recovering to state.db")
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(current, st) {
		f.Close()
		return nil, errors.New("gateway lock changed during recovery")
	}
	return f, nil
}

func crossVMFS(path string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	mount, kind := "", ""
	for _, line := range strings.Split(string(data), "\n") {
		left, right, found := strings.Cut(line, " - ")
		if !found {
			continue
		}
		fields := strings.Fields(left)
		if len(fields) < 5 {
			continue
		}
		dir := strings.ReplaceAll(fields[4], `\040`, " ")
		if len(dir) > len(mount) && (dir == "/" || dir == abs || strings.HasPrefix(abs, dir+"/")) {
			mount = dir
			kind, _, _ = strings.Cut(right, " ")
		}
	}
	return kind == "virtiofs" || kind == "9p"
}

func FreeDisk(path string) (int64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}
