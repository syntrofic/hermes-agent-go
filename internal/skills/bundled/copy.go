package bundled

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func umask() fs.FileMode {
	m := syscall.Umask(0)
	syscall.Umask(m)
	return fs.FileMode(m)
}

// copyFile is shutil.copy2 from the source tree (mode bits kept).
func (s *Source) copyFile(rel, dest string) error {
	in, err := s.FS.Open(rel)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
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
	return os.Chmod(dest, s.Mode(rel))
}

// CopyDir is _copy_dir(src, dest): shutil.copytree with the runtime-cache ignore. dest must not exist.
func (s *Source) CopyDir(dir, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if exists(dest) {
		return &fs.PathError{Op: "copytree", Path: dest, Err: fs.ErrExist}
	}
	isFile := func(rel string) bool { return s.isFile(dir + "/" + rel) }
	if err := os.Mkdir(dest, 0o755); err != nil {
		return err
	}
	var skip []string
	err := fs.WalkDir(s.FS, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel := strings.TrimPrefix(p, dir+"/")
		for _, sk := range skip {
			if strings.HasPrefix(rel, sk+"/") {
				return nil
			}
		}
		if isRuntimeCache(rel, d.IsDir(), isFile) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.Mkdir(target, 0o755)
		}
		return s.copyFile(p, target)
	})
	return err
}

// copyTreeDisk is shutil.copytree(symlinks=True) on disk (used by the cross-device move fallback).
func copyTreeDisk(src, dest string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dest, rel)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, target)
		case info.IsDir():
			return os.MkdirAll(target, info.Mode().Perm())
		default:
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(target, b, info.Mode().Perm())
		}
	})
}
