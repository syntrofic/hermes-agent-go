package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"
	"unicode/utf8"
)

// Use the same sidecar as MemoryStore._file_lock. Locking the content file
// would cease to serialize writers as soon as the first rename succeeds.
func lockMemoryFile(path string) (*os.File, error) {
	if info, err := os.Lstat(filepath.Dir(path)); err != nil || !info.IsDir() {
		return nil, errors.New("invalid memories directory")
	}
	f, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = errors.New("invalid memory lock")
	}
	if err == nil {
		if s, ok := st.Sys().(*syscall.Stat_t); ok && s.Nlink != 1 {
			err = errors.New("invalid memory lock")
		}
	}
	if err == nil {
		err = f.Chmod(0600)
	}
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func distinctEntries(entries []string) []string {
	out := make([]string, 0, len(entries))
	seen := map[string]bool{}
	for _, entry := range entries {
		if !seen[entry] {
			seen[entry] = true
			out = append(out, entry)
		}
	}
	return out
}

// MemoryEntries shares the agent tool's BOM, newline and delimiter handling
// with read-only panels. Preserve duplicate occurrences for positional IDs.
func MemoryEntries(home, target string) ([]string, int64, error) {
	path := memoryPath(Env{HermesHome: home}, target)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, 0, err
	}
	entries, ok, _ := readMemoryFile(path)
	if !ok {
		return nil, 0, errors.New("cannot read " + filepath.Base(path))
	}
	return entries, info.ModTime().Unix(), nil
}

func memorySnapshot(path, raw string) (string, error) {
	base := path + ".bak." + strconv.FormatInt(time.Now().Unix(), 10)
	for i := 0; i < 1000; i++ {
		name := base
		if i > 0 {
			name += "." + strconv.Itoa(i)
		}
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(raw)
		if err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			os.Remove(name)
			return "", err
		}
		return name, nil
	}
	return "", errors.New("memory backup name collision")
}

// An oversized entry may include unseparated hand edits. Refuse new text
// and keep an exclusive recovery copy before dropping such an entry.
func guardMemoryDrift(path, raw string, before, after []string, limit int) (string, error) {
	oversized, removed := false, false
	for _, s := range before {
		if utf8.RuneCountInString(s) > limit {
			oversized = true
			if !slices.Contains(after, s) {
				removed = true
			}
		}
	}
	if !oversized {
		return "", nil
	}
	changed := false
	for _, s := range after {
		if !slices.Contains(before, s) {
			changed = true
			break
		}
	}
	if !changed && !removed {
		return "", nil
	}
	backup, err := memorySnapshot(path, raw)
	if err != nil {
		return "", fmt.Errorf("Refusing to write %s: cannot back up oversized entry: %w", filepath.Base(path), err)
	}
	if changed {
		return backup, fmt.Errorf("Refusing to write %s: it holds an entry larger than the whole store's char limit. A snapshot was saved to %s. Resolve the drift first — then retry.", filepath.Base(path), backup)
	}
	return backup, nil
}

// ChangeMemoryEntry resolves a selected card against the fresh locked file,
// then applies the edit to the deduplicated view used by the agent.
func ChangeMemoryEntry(home, target string, locate func([]string) (int, error), replacement *string) error {
	path := memoryPath(Env{HermesHome: home}, target)
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return errors.New(filepath.Base(path) + " not found")
	}
	lock, err := lockMemoryFile(path)
	if err != nil {
		return err
	}
	defer lock.Close()
	entries, ok, raw := readMemoryFile(path)
	if !ok {
		return errors.New("cannot read " + filepath.Base(path))
	}
	idx, err := locate(entries)
	if err != nil {
		return err
	}
	if idx < 0 || idx >= len(entries) {
		return errors.New("memory node id is stale — refresh the graph")
	}
	before := distinctEntries(entries)
	idx = slices.Index(before, entries[idx])
	next := slices.Clone(before)
	if replacement == nil {
		next = slices.Delete(next, idx, idx+1)
	} else {
		next[idx] = *replacement
	}
	limit := memoryCharCap(target)
	if _, err := guardMemoryDrift(path, raw, before, next, limit); err != nil {
		return err
	}
	if n := memoryCharCount(next); replacement != nil && n > limit {
		return fmt.Errorf("Replacement would put memory at %s/%s chars. Shorten the new content.", commaInt(n), commaInt(limit))
	}
	if _, ok, live := readMemoryFile(path); !ok || live != raw {
		return errors.New("memory node id is stale — refresh the graph")
	}
	return atomicWriteMemory(path, next)
}
