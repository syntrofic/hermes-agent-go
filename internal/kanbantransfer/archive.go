package kanbantransfer

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func lexists(path string) bool { _, err := os.Lstat(path); return err == nil }

func createArchive(dst, root, name string) (string, error) {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		out.Close()
		if !complete {
			_ = os.Remove(dst)
		}
	}()
	gz := gzip.NewWriter(out)
	tarball := tar.NewWriter(gz)
	err = filepath.WalkDir(filepath.Join(root, name), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("Unsupported archive member type: %s", path)
		}
		h, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(rel)
		if err = tarball.WriteHeader(h); err != nil || info.IsDir() {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(tarball, file)
		return err
	})
	if err != nil {
		return "", err
	}
	if err = tarball.Close(); err != nil {
		return "", err
	}
	if err = gz.Close(); err != nil {
		return "", err
	}
	if err = out.Close(); err != nil {
		return "", err
	}
	complete = true
	return dst, nil
}

// Extract to a private directory without touching board state. Stream regular
// files only and bound both disk and inode use.
func extractArchive(path, dest string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, e := f.Stat(); e != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("archive is not a regular file")
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	dir, err := os.OpenRoot(dest)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	reader := tar.NewReader(gz)
	root := ""
	budget := int64(8 << 30)
	for count := 0; ; count++ {
		hdr, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if count >= 100000 || hdr.Size < 0 || hdr.Size > budget {
			return "", fmt.Errorf("kanban archive exceeds import limits")
		}
		budget -= hdr.Size
		name := strings.TrimSuffix(hdr.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") || !filepath.IsLocal(name) {
			return "", fmt.Errorf("Unsafe archive member path: %s", hdr.Name)
		}
		if !strings.Contains(name, "/") && (hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA) {
			continue
		}
		part, _, _ := strings.Cut(name, "/")
		if root == "" {
			root = part
		}
		if root != part {
			return "", fmt.Errorf("a kanban board archive must contain exactly one top-level directory")
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := dir.MkdirAll(name, 0700); err != nil {
				return "", err
			}
		case tar.TypeReg, tar.TypeRegA:
			if name == root {
				return "", fmt.Errorf("a kanban board archive must contain exactly one top-level directory")
			}
			if (name == root+"/manifest.json" || name == root+"/board.json") && hdr.Size > 1<<20 {
				return "", fmt.Errorf("board metadata exceeds import limits")
			}
			if err := dir.MkdirAll(filepath.Dir(name), 0700); err != nil {
				return "", err
			}
			target, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return "", err
			}
			_, err = io.CopyN(target, reader, hdr.Size)
			closeErr := target.Close()
			if err != nil {
				return "", err
			}
			if closeErr != nil {
				return "", closeErr
			}
		default:
			return "", fmt.Errorf("Unsupported archive member type: %s", hdr.Name)
		}
	}
	if root == "" {
		return "", fmt.Errorf("a kanban board archive must contain exactly one top-level directory")
	}
	if _, err := io.Copy(io.Discard, io.LimitReader(gz, 1<<20)); err != nil {
		return "", err
	}
	return root, nil
}

func promoteTree(src, dest string) error {
	if err := os.Rename(src, dest); err == nil {
		return nil
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return os.CopyFS(dest, os.DirFS(src))
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}
