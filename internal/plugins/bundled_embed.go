package plugins

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// bundledFS holds the manifests of official v0.23.6's bundled plugins/ tree (plugin.yaml, plugin.yml,
// plugin.json at their relative paths), copied by scripts/dump_bundled_plugins.py. Discovery, status
// and enable/disable read manifests only; Python plugin code is never shipped or run (D10).
//
//go:embed data/bundled
var bundledFS embed.FS

var (
	bundledOnce sync.Once
	bundledDir  string
)

// materializedBundledDir writes the embedded manifests once per content hash under the OS temp
// directory (read-only data, safe to share between processes: built in a sibling and renamed into
// place) and returns that directory; "" when it cannot be written.
func materializedBundledDir() string {
	bundledOnce.Do(func() {
		sub, err := fs.Sub(bundledFS, "data/bundled")
		if err != nil {
			return
		}
		var files []string
		_ = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				files = append(files, p)
			}
			return nil
		})
		sort.Strings(files)
		h := sha256.New()
		for _, f := range files {
			b, _ := fs.ReadFile(sub, f)
			h.Write([]byte(f + "\x00"))
			h.Write(b)
			h.Write([]byte{0})
		}
		dir := filepath.Join(os.TempDir(), "hermes-agent-go-bundled-plugins-"+hex.EncodeToString(h.Sum(nil))[:16])
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			bundledDir = dir
			return
		}
		tmp, err := os.MkdirTemp(os.TempDir(), ".hermes-agent-go-bundled-")
		if err != nil {
			return
		}
		for _, f := range files {
			b, _ := fs.ReadFile(sub, f)
			p := filepath.Join(tmp, filepath.FromSlash(f))
			if os.MkdirAll(filepath.Dir(p), 0o755) != nil || os.WriteFile(p, b, 0o644) != nil {
				os.RemoveAll(tmp)
				return
			}
		}
		os.Chmod(tmp, 0o755)
		if err := os.Rename(tmp, dir); err != nil {
			os.RemoveAll(tmp)
			if st, err := os.Stat(dir); err != nil || !st.IsDir() {
				return
			}
		}
		bundledDir = dir
	})
	return bundledDir
}
