// Package pyjsonfile reads and writes the JSON stores official Hermes keeps with
// utils.atomic_json_write (indent=2, ensure_ascii=False, insertion order) and guards with flock.
package pyjsonfile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// LoadObject reads a JSON object; ok=false when the file is missing, unreadable, malformed or not
// an object (callers treat that as {}). A UTF-8 BOM is accepted (utf-8-sig).
func LoadObject(path string) (*pyval.Map, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return pyval.NewMap(), false
	}
	v, err := pyval.FromJSON(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
	if m, ok := v.(*pyval.Map); ok && err == nil {
		return m, true
	}
	return pyval.NewMap(), false
}

// Load is LoadObject without the ok flag ({} on any failure).
func Load(path string) *pyval.Map {
	m, _ := LoadObject(path)
	return m
}

// SaveAtomic is atomic_json_write(path, data, mode=mode): a temp file created with mode in the same
// directory (prefix ".<stem>_"), fsynced, then renamed over path.
func SaveAtomic(path string, data any, mode os.FileMode) error {
	dir := filepath.Dir(path)
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	f, err := os.CreateTemp(dir, "."+stem+"_*.tmp")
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
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.WriteString(DumpIndent2(data)); err != nil {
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
	os.Chmod(path, mode)
	ok = true
	return nil
}

// ErrLockTimeout is returned by WithFlock when the lock stays held past the timeout.
var ErrLockTimeout = errors.New("lock timeout")

// WithFlock runs fn holding an exclusive flock on lockPath (created 0666&umask, opened for append),
// polling every 50 ms until timeout (<=0: wait forever).
func WithFlock(lockPath string, timeout time.Duration, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o777); err != nil {
		return err
	}
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o666)
	if err != nil {
		return err
	}
	defer f.Close()
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		if timeout > 0 && time.Now().After(deadline) {
			return ErrLockTimeout
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}
