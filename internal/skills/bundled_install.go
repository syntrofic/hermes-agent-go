package skills

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// BundledInstall describes an installation resolved locally, before any Hub fetch.
type BundledInstall struct {
	Name, Path string
	Restored   bool
}

var bundledInstallMu sync.Mutex

func InstallBundled(identifier string) (*BundledInstall, error) {
	return defaultHub().InstallBundled(identifier)
}

// InstallBundled accepts a bare bundled name and the two Hub spellings of this
// repository. A nil result without error means the normal source router should run.
func (h ProfileHub) InstallBundled(identifier string) (*BundledInstall, error) {
	id := strings.Trim(strings.TrimSpace(identifier), "/")
	lower := strings.ToLower(id)
	if id == "" || (strings.Contains(id, "/") && !strings.HasPrefix(lower, "nousresearch/hermes-agent/skills/") && !strings.HasPrefix(lower, "skills-sh/nousresearch/hermes-agent/")) {
		return nil, nil
	}
	name := filepath.Base(id)
	root := BundledSkillsDir()
	src := bundledByName(DiscoverBundled(root))[name]
	if src == "" {
		return nil, nil
	}
	rel, err := safeRelInstallPath(src, root)
	if err != nil {
		return nil, err
	}
	bundledInstallMu.Lock()
	defer bundledInstallMu.Unlock()
	if err := h.Ensure(); err != nil {
		return nil, err
	}
	if _, ok := h.Lock().Get(name); ok {
		return nil, fmt.Errorf("'%s' is a built-in skill, but a skill installed from the hub uses the same name and shadows it. To get the built-in back: `hermes skills uninstall %s`, then `hermes skills install %s`.", name, name, name)
	}
	for _, md := range rglobSkillMDs(h.Skills) {
		if !IsExcludedSkillPath(md, "") && isFile(md) && ReadSkillName(md, filepath.Base(filepath.Dir(md))) == name {
			return &BundledInstall{Name: name, Path: filepath.Dir(md)}, nil
		}
	}
	dest := filepath.Join(h.Skills, rel)
	if md := filepath.Join(dest, "SKILL.md"); isFile(md) && ReadSkillName(md, name) == name {
		return &BundledInstall{Name: name, Path: dest}, nil
	}
	if buildExternalSkillIndex(filepath.Dir(h.Skills))[name] {
		return &BundledInstall{Name: name}, nil
	}
	if err := h.restoreBuiltin(src, rel); err != nil {
		return nil, fmt.Errorf("Could not copy the built-in skill '%s' to %s: %w", name, dest, err)
	}
	manifest := h.readManifest()
	manifest[name] = DirHash(src, false)
	if err := h.writeManifest(manifest); err != nil {
		return nil, err
	}
	h.reactivateBuiltin(name)
	return &BundledInstall{Name: name, Path: dest, Restored: true}, nil
}

func (h ProfileHub) restoreBuiltin(src, rel string) error {
	dest, err := h.ResolveLockInstallPath(rel, filepath.Base(rel))
	if err != nil {
		return err
	}
	if lexists(filepath.Join(dest, "SKILL.md")) {
		return fmt.Errorf("the directory holds a different skill's SKILL.md")
	}
	for _, p := range rglobAll(dest) {
		if isSymlink(filepath.Join(dest, p)) {
			return fmt.Errorf("the leftover directory contains a symlink or junction")
		}
	}
	for _, path := range []string{".bundled_manifest", ".curator_suppressed"} {
		if isSymlink(filepath.Join(h.Skills, path)) {
			return fmt.Errorf("unsafe symlink: %s", path)
		}
	}
	if err := os.MkdirAll(dest, 0755); err != nil {
		return err
	}
	in, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	// Copy SKILL.md last so a failed support-file copy remains retryable.
	files := rglobAll(src)
	sort.SliceStable(files, func(i, j int) bool { return files[i] != "SKILL.md" && files[j] == "SKILL.md" })
	for _, file := range files {
		if isRuntimeCache(file, src) {
			continue
		}
		info, err := in.Stat(file)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if err := out.MkdirAll(file, 0755); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if err := copyMissingBuiltin(in, out, file, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

func copyMissingBuiltin(in, out *os.Root, path string, mode os.FileMode) error {
	src, err := in.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := out.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if os.IsExist(err) && path != "SKILL.md" {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = out.Remove(path)
	}
	return err
}

func (h ProfileHub) reactivateBuiltin(name string) {
	names := h.suppressedNames()
	if names[name] {
		delete(names, name)
		body := strings.Join(sortedKeys(names), "\n")
		if body != "" {
			body += "\n"
		}
		_ = AtomicWrite(filepath.Join(h.Skills, ".curator_suppressed"), []byte(body), false)
	}
	// Only tracked, prunable built-ins can have a curator archive to clear.
	cfg, err := config.LoadUser(filepath.Join(filepath.Dir(h.Skills), "config.yaml"))
	if err != nil || cfg == nil {
		return
	}
	curator, _ := cfg.M["curator"].(*pyval.Map)
	if curator == nil || curator.M["prune_builtins"] != true {
		return
	}
	usage := jsonState{path: filepath.Join(h.Skills, ".usage.json"), empty: pyval.NewMap}
	if !isFile(usage.path) || isSymlink(usage.path) || isSymlink(usage.path+".lock") {
		return
	}
	_, _ = usage.update(func(m *pyval.Map) bool {
		rec, _ := m.M[name].(*pyval.Map)
		if rec == nil || rec.M["state"] == "active" {
			return false
		}
		rec.Set("state", "active")
		rec.Set("archived_at", nil)
		return true
	}, false)
}
