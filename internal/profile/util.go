package profile

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }
func isDir(p string) bool  { st, err := os.Stat(p); return err == nil && st.IsDir() }

func mkdirAll(p string, mode fs.FileMode) error {
	if err := os.MkdirAll(p, mode); err != nil {
		return err
	}
	return os.Chmod(p, mode)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	perm := st.Mode().Perm()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	// Force mode: OpenFile is masked by umask (0o644 → 0o600), unlike shutil.copy2.
	if err := os.Chmod(dst, perm); err != nil {
		return err
	}
	return os.Chtimes(dst, st.ModTime(), st.ModTime())
}

func seedFileIfMissing(path, text string, mode fs.FileMode) {
	if exists(path) {
		return
	}
	_ = os.WriteFile(path, []byte(text), mode)
	_ = os.Chmod(path, mode)
}

func dropOtherAccess(p string) {
	st, err := os.Stat(p)
	if err != nil {
		return
	}
	if m := st.Mode().Perm(); m&0o007 != 0 {
		_ = os.Chmod(p, m&^0o007)
	}
}

func nonExportable(directory string, names []string) map[string]bool {
	ignored := map[string]bool{}
	for _, entry := range names {
		if entry == "__pycache__" || strings.HasSuffix(entry, ".sock") || strings.HasSuffix(entry, ".tmp") ||
			strings.HasSuffix(entry, ".pyc") || strings.HasSuffix(entry, ".pyo") {
			ignored[entry] = true
			continue
		}
		st, err := os.Lstat(filepath.Join(directory, entry))
		if err != nil {
			ignored[entry] = true
			continue
		}
		m := st.Mode()
		if !(m.IsRegular() || m.IsDir() || m&os.ModeSymlink != 0) {
			ignored[entry] = true
		}
	}
	return ignored
}

func copyTree(src, dst string, ignore func(dir string, names []string) map[string]bool) error {
	return copyTreeInto(src, dst, ignore, false)
}

func copyTreeInto(src, dst string, ignore func(dir string, names []string) map[string]bool, dirsExistOK bool) error {
	if !dirsExistOK {
		if err := os.Mkdir(dst, 0o755); err != nil && !os.IsExist(err) {
			return err
		}
		if st, err := os.Stat(src); err == nil {
			_ = os.Chmod(dst, st.Mode().Perm())
		}
	} else if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	skip := map[string]bool{}
	if ignore != nil {
		skip = ignore(src, names)
	}
	for _, e := range entries {
		name := e.Name()
		if skip[name] {
			continue
		}
		from := filepath.Join(src, name)
		to := filepath.Join(dst, name)
		info, err := os.Lstat(from)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(from)
			if err != nil {
				return err
			}
			if err := os.Symlink(target, to); err != nil {
				return err
			}
		case info.IsDir():
			if err := copyTreeInto(from, to, ignore, dirsExistOK); err != nil {
				return err
			}
		default:
			if err := copyFile(from, to); err != nil {
				return err
			}
		}
	}
	return nil
}

func activeProfileName() string {
	root := defaultRoot()
	b, err := os.ReadFile(filepath.Join(root, "active_profile"))
	if err != nil {
		return "default"
	}
	s := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if s == "" {
		return "default"
	}
	return s
}

func defaultRoot() string {
	if h := strings.TrimSpace(os.Getenv("HERMES_HOME")); h != "" {
		if filepath.Base(filepath.Dir(h)) == "profiles" {
			return filepath.Dir(filepath.Dir(h))
		}
		return h
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".hermes")
}

func profilesRoot() string { return filepath.Join(defaultRoot(), "profiles") }

func profileDir(canon string) string {
	if canon == "default" {
		return defaultRoot()
	}
	return filepath.Join(profilesRoot(), canon)
}

func hermesHome() string {
	if h := strings.TrimSpace(os.Getenv("HERMES_HOME")); h != "" {
		return h
	}
	return defaultRoot()
}

func clearNamedProfileDeleted(dir string) {
	_ = os.Remove(filepath.Join(filepath.Dir(dir), ".deleted", filepath.Base(dir)))
}
