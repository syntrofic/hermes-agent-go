package bundled

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// runtimeCacheDirs is tools.skills_sync_optional._RUNTIME_CACHE_DIRS.
var runtimeCacheDirs = map[string]bool{"__pycache__": true, ".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true}

// isRuntimeCache is _is_runtime_cache over a tree: rel is skill-relative, isDir/hasFile answer for it.
func isRuntimeCache(rel string, isDir bool, isFile func(string) bool) bool {
	parts := strings.Split(rel, "/")
	for _, p := range parts[:len(parts)-1] {
		if runtimeCacheDirs[p] {
			return true
		}
	}
	name := parts[len(parts)-1]
	if runtimeCacheDirs[name] && isDir {
		return true
	}
	ext := path.Ext(name)
	if ext == ".pyc" || ext == ".pyo" {
		return isFile(strings.TrimSuffix(rel, ext) + ".py")
	}
	return false
}

// diskEntries is sorted(directory.rglob("*")) relative to dir: symlinked dirs are listed, not
// descended (pathlib before 3.13); isFile follows links like Path.is_file().
func diskEntries(dir string) []entry {
	var out []entry
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		out = append(out, entry{rel: rel, parts: strings.Split(rel, "/"), isDir: d.IsDir()})
		return nil
	})
	sortByParts(out)
	return out
}

func diskIsFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// DirHash is tools.skills_sync.dir_hash(directory): MD5 over (relative path, bytes) of every file
// in sorted rglob order, generated runtime caches excluded unless includeRuntimeCache.
func DirHash(dir string, includeRuntimeCache bool) string {
	h := md5.New()
	isFile := func(rel string) bool { return diskIsFile(filepath.Join(dir, filepath.FromSlash(rel))) }
	for _, e := range diskEntries(dir) {
		full := filepath.Join(dir, filepath.FromSlash(e.rel))
		if !includeRuntimeCache && isRuntimeCache(e.rel, e.isDir, isFile) {
			continue
		}
		if !diskIsFile(full) {
			continue
		}
		b, err := os.ReadFile(full)
		if err != nil {
			break // official: suppress(OSError) around the whole loop
		}
		h.Write([]byte(e.rel))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// dirHashFS is dir_hash over a bundled source subtree.
func (s *Source) dirHash(dir string) string {
	if s.Dir != "" {
		return DirHash(filepath.Join(s.Dir, filepath.FromSlash(dir)), false)
	}
	h := md5.New()
	es := walkFS(s.FS, dir)
	sortByParts(es)
	isFile := func(rel string) bool { return s.isFile(dir + "/" + rel) }
	for _, e := range es {
		if e.isDir || isRuntimeCache(e.rel, e.isDir, isFile) {
			continue
		}
		b, err := fs.ReadFile(s.FS, dir+"/"+e.rel)
		if err != nil {
			break
		}
		h.Write([]byte(e.rel))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ContentHash is tools.skills_guard.content_hash: "sha256:" + 16 hex of SHA-256 over
// (POSIX rel path + NUL, bytes) ordered by the rel-path string.
func ContentHash(p string) string {
	st, err := os.Stat(p)
	if err == nil && !st.IsDir() {
		b, _ := os.ReadFile(p)
		sum := sha256.Sum256(b)
		return "sha256:" + hex.EncodeToString(sum[:])[:16]
	}
	type item struct{ rel, full string }
	var items []item
	for _, e := range diskEntries(p) {
		full := filepath.Join(p, filepath.FromSlash(e.rel))
		if diskIsFile(full) {
			items = append(items, item{e.rel, full})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].rel < items[j].rel })
	h := sha256.New()
	for _, it := range items {
		b, _ := os.ReadFile(it.full)
		h.Write([]byte(it.rel + "\x00"))
		h.Write(b)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))[:16]
}

// skillFileList is _skill_file_list: package files (runtime caches excluded), sorted rglob order.
func skillFileList(dir string) []string {
	out := []string{}
	isFile := func(rel string) bool { return diskIsFile(filepath.Join(dir, filepath.FromSlash(rel))) }
	for _, e := range diskEntries(dir) {
		if isRuntimeCache(e.rel, e.isDir, isFile) || !isFile(e.rel) {
			continue
		}
		out = append(out, e.rel)
	}
	return out
}

// readSkillNameText is tools.skill_usage.read_skill_name over SKILL.md text.
func readSkillNameText(text, fallback string) string {
	text = strings.TrimPrefix(text, "\ufeff")
	r := []rune(text)
	if len(r) > 4000 {
		r = r[:4000]
	}
	raw := strings.Split(string(r), "\n")
	lines := make([]string, len(raw))
	for i, l := range raw {
		lines[i] = strings.TrimSpace(l)
	}
	start := -1
	for i, l := range lines {
		if l == "---" {
			start = i
			break
		}
	}
	if start < 0 {
		return fallback
	}
	block := lines[start+1:]
	for i, l := range block {
		if l == "---" {
			block = block[:i]
			break
		}
	}
	for _, l := range block {
		if strings.HasPrefix(l, "name:") {
			v := strings.Trim(strings.TrimSpace(strings.SplitN(l, ":", 2)[1]), "\"'")
			if v != "" {
				return v
			}
		}
	}
	return fallback
}

// ReadSkillName is read_skill_name(skill_md, fallback) for a file on disk.
func ReadSkillName(skillMD, fallback string) string {
	b, err := os.ReadFile(skillMD)
	if err != nil {
		return fallback
	}
	return readSkillNameText(decodeReplace(b), fallback)
}

func (s *Source) readSkillName(rel, fallback string) string {
	b, err := fs.ReadFile(s.FS, rel)
	if err != nil {
		return fallback
	}
	return readSkillNameText(decodeReplace(b), fallback)
}

// decodeReplace is bytes.decode("utf-8", errors="replace").
func decodeReplace(b []byte) string { return strings.ToValidUTF8(string(b), "\ufffd") }
