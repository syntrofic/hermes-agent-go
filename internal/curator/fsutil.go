package curator

import (
	"os"
	"path/filepath"
	"syscall"
)

// defaultNewFileMode is utils.files.default_new_file_mode (0o666 & ~umask).
func defaultNewFileMode() os.FileMode {
	old := syscall.Umask(0o077)
	syscall.Umask(old)
	return os.FileMode(0o666 &^ old)
}

// atomicWrite is utils.files._atomic_write: mkstemp (0600) beside path, fsync, rename. mode < 0
// means "no explicit mode": a new target gets the umask default, an existing one keeps 0600.
func atomicWrite(path string, data []byte, prefix string, mode os.FileMode, explicit bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if !explicit {
		if _, err := os.Stat(path); err != nil {
			mode, explicit = defaultNewFileMode(), true
		}
	}
	f, err := os.CreateTemp(filepath.Dir(path), prefix+"*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	if explicit {
		if err := f.Chmod(mode); err != nil {
			f.Close()
			return err
		}
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// atomicWriteText is utils.atomic_write_text (no mode, no preserve).
func atomicWriteText(path, content, prefix string) error {
	return atomicWrite(path, []byte(content), prefix, 0, false)
}

// atomicJSONWrite is utils.atomic_json_write(indent=2, sort_keys=True, ensure_ascii=False):
// the existing file's mode is preserved.
func atomicJSONWrite(path string, data any) error {
	body := dumpJSON(data, 2, true, false)
	base := filepath.Base(path)
	stem := base
	if ext := filepath.Ext(base); ext != "" && ext != base {
		stem = base[:len(base)-len(ext)]
	}
	if st, err := os.Stat(path); err == nil {
		return atomicWrite(path, []byte(body), "."+stem+"_", st.Mode().Perm(), true)
	}
	return atomicWrite(path, []byte(body), "."+stem+"_", 0, false)
}

// fileLock is skill_file_lock: an exclusive flock on lockPath for a read-modify-write cycle.
func fileLock(lockPath string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func lexists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
