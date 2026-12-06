package profile

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
)

type ownedEntry struct {
	Src  string
	Rel  []string
	IsDir bool
}

func ownedEntries(staged string, mf DistributionManifest) ([]ownedEntry, error) {
	var explicit []string
	for _, p := range mf.DistributionOwned {
		p = strings.Trim(strings.TrimSpace(p), "/")
		if p != "" {
			explicit = append(explicit, p)
		}
	}
	exclude := userOwnedExclude()
	var out []ownedEntry
	if len(explicit) == 0 {
		ents, err := os.ReadDir(staged)
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			name := e.Name()
			if exclude[name] || isInstallerOwnedPath([]string{name}) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, ownedEntry{
				Src: filepath.Join(staged, name),
				Rel: []string{name},
				IsDir: info.IsDir(),
			})
		}
		return out, nil
	}
	for _, rel := range explicit {
		parts, err := normalizeArchiveParts(rel)
		if err != nil {
			continue
		}
		if exclude[parts[0]] || isInstallerOwnedPath(parts) {
			continue
		}
		src := filepath.Join(append([]string{staged}, parts...)...)
		st, err := os.Lstat(src)
		if err != nil {
			continue
		}
		out = append(out, ownedEntry{Src: src, Rel: parts, IsDir: st.IsDir()})
	}
	return out, nil
}

func removeExisting(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
		return os.RemoveAll(path)
	}
	return os.Remove(path)
}

func copyFilePreserve(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, st.Mode().Perm())
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Chmod(st.Mode().Perm())
}

func copyDistTree(src, dest string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if info.Mode()&os.ModeSymlink != 0 {
			return distErrf("Profile distributions cannot contain symlinks: %s", rel)
		}
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return copyFilePreserve(path, target)
	})
}

func replaceEntry(src, dest string) error {
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		if err := removeExisting(dest); err != nil {
			return err
		}
		return copyFilePreserve(src, dest)
	}
	holder := filepath.Join(filepath.Dir(dest), DistSwapDir)
	token := uuid.New().String()
	token = strings.ReplaceAll(token, "-", "")
	staging := filepath.Join(holder, filepath.Base(dest)+".staging-"+token)
	backup := filepath.Join(holder, filepath.Base(dest)+".old-"+token)
	if err := os.MkdirAll(holder, 0o755); err != nil {
		return err
	}
	defer func() {
		_ = os.RemoveAll(staging)
		_ = os.Remove(holder) // only if empty
	}()
	if err := copyDistTree(src, staging); err != nil {
		return err
	}
	if _, err := os.Lstat(dest); err == nil {
		if err := os.Rename(dest, backup); err != nil {
			return err
		}
	}
	if err := os.Rename(staging, dest); err != nil {
		if _, e2 := os.Lstat(backup); e2 == nil {
			_ = os.Rename(backup, dest)
		}
		return err
	}
	_ = removeExisting(backup)
	return nil
}

func refuseSymlink(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return distErrf("%s is a symlink; refusing to replace it — remove the link "+
			"(or replace it with a real directory) and re-run", path)
	}
	return nil
}

func realDir(base string, parts []string) (string, error) {
	path := base
	for _, part := range parts {
		path = filepath.Join(path, part)
		if err := refuseSymlink(path); err != nil {
			return "", err
		}
		st, err := os.Lstat(path)
		if err == nil && !st.IsDir() {
			if err := removeExisting(path); err != nil {
				return "", err
			}
		}
		if err := os.MkdirAll(path, 0o755); err != nil {
			return "", err
		}
	}
	return path, nil
}

func isContainer(path string, rel []string) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if rel[0] == "skills" {
		// No SKILL.md in path or ancestors within rel.
		cur := path
		for i := len(rel); i >= 1; i-- {
			if _, err := os.Stat(filepath.Join(cur, "SKILL.md")); err == nil {
				return false
			}
			cur = filepath.Dir(cur)
		}
		return true
	}
	ents, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == "DESCRIPTION.md" || strings.HasPrefix(name, ".") {
			continue
		}
		return false
	}
	return true
}

func mergesPerRoot(src string, rel []string) bool {
	st, err := os.Lstat(src)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	return len(rel) == 1 || isContainer(src, rel) || pathContainsPrivateStore(rel)
}

func refuseStoreAncestorReplacement(dest string, rel []string) error {
	st, err := os.Lstat(dest)
	if err != nil {
		return nil
	}
	if pathContainsPrivateStore(rel) && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
		return distErrf("%s is a directory that holds credential stores, and the distribution ships a "+
			"file named %s; refusing to replace it", dest, strings.Join(rel, "/"))
	}
	return nil
}

func refuseSymlinkedContainers(src, dest string, rel []string) error {
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, child := range ents {
		parts := append(append([]string{}, rel...), child.Name())
		if isInstallerOwnedPath(parts) {
			continue
		}
		childSrc := filepath.Join(src, child.Name())
		childDest := filepath.Join(dest, child.Name())
		if mergesPerRoot(childSrc, parts) {
			if err := refuseSymlink(childDest); err != nil {
				return err
			}
			if err := refuseSymlinkedContainers(childSrc, childDest, parts); err != nil {
				return err
			}
		} else {
			if err := refuseStoreAncestorReplacement(childDest, parts); err != nil {
				return err
			}
		}
	}
	return nil
}

func refuseSymlinkedTargets(target string, entries []ownedEntry) error {
	for _, e := range entries {
		depth := len(e.Rel)
		if !e.IsDir {
			depth = len(e.Rel) - 1
		}
		path := target
		for _, part := range e.Rel[:depth] {
			path = filepath.Join(path, part)
			if err := refuseSymlink(path); err != nil {
				return err
			}
		}
		if mergesPerRoot(e.Src, e.Rel) {
			if err := refuseSymlinkedContainers(e.Src, path, e.Rel); err != nil {
				return err
			}
		} else {
			leaf := filepath.Join(path, e.Rel[len(e.Rel)-1])
			if depth == len(e.Rel) {
				leaf = path // shouldn't happen for files
			}
			if !e.IsDir {
				leaf = filepath.Join(append([]string{target}, e.Rel...)...)
			}
			if err := refuseStoreAncestorReplacement(leaf, e.Rel); err != nil {
				return err
			}
		}
	}
	return nil
}

func mergeDir(src, dest string, rel []string) error {
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, child := range ents {
		parts := append(append([]string{}, rel...), child.Name())
		if isInstallerOwnedPath(parts) {
			continue
		}
		if partsEqual(parts, cronStoreRel) {
			continue
		}
		childSrc := filepath.Join(src, child.Name())
		if mergesPerRoot(childSrc, parts) {
			sub, err := realDir(dest, []string{child.Name()})
			if err != nil {
				return err
			}
			if err := mergeDir(childSrc, sub, parts); err != nil {
				return err
			}
		} else {
			if err := replaceEntry(childSrc, filepath.Join(dest, child.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func shippedCronStore(entries []ownedEntry) string {
	for _, e := range entries {
		if partsEqual(e.Rel, cronStoreRel) {
			return e.Src
		}
		if len(e.Rel) == 1 && e.Rel[0] == "cron" {
			p := filepath.Join(e.Src, "jobs.json")
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
				return p
			}
		}
	}
	return ""
}

func mergeCronStore(src, home string) error {
	shipped, err := cron.LoadJobsFile(src)
	if err != nil {
		return distErrf("Could not merge cron jobs into %s: %v", filepath.Join(home, "cron", "jobs.json"), err)
	}
	reason := "Installed from a profile distribution; review it, then resume."
	if err := cron.ImportJobDefinitions(home, shipped, reason); err != nil {
		return distErrf("Could not merge cron jobs into %s: %v", filepath.Join(home, "cron", "jobs.json"), err)
	}
	return nil
}

func copyDistPayload(staged, target string, mf DistributionManifest, preserveConfig bool) error {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	entries, err := ownedEntries(staged, mf)
	if err != nil {
		return err
	}
	if err := refuseSymlinkedTargets(target, entries); err != nil {
		return err
	}
	if cronSrc := shippedCronStore(entries); cronSrc != "" {
		if _, err := realDir(target, cronStoreRel[:1]); err != nil {
			return err
		}
		if err := mergeCronStore(cronSrc, target); err != nil {
			return err
		}
	}
	for _, e := range entries {
		if partsEqual(e.Rel, cronStoreRel) {
			continue
		}
		if len(e.Rel) == 1 {
			name := e.Rel[0]
			if name == EnvTemplateFilename {
				if err := replaceEntry(e.Src, filepath.Join(target, EnvExampleFilename)); err != nil {
					return err
				}
				continue
			}
			if name == "config.yaml" && preserveConfig {
				if _, err := os.Stat(filepath.Join(target, "config.yaml")); err == nil {
					continue
				}
			}
		}
		if mergesPerRoot(e.Src, e.Rel) {
			dest, err := realDir(target, e.Rel)
			if err != nil {
				return err
			}
			if err := mergeDir(e.Src, dest, e.Rel); err != nil {
				return err
			}
			continue
		}
		parent, err := realDir(target, e.Rel[:len(e.Rel)-1])
		if err != nil {
			return err
		}
		if err := replaceEntry(e.Src, filepath.Join(parent, e.Rel[len(e.Rel)-1])); err != nil {
			return err
		}
	}
	dropOtherAccess(filepath.Join(target, "config.yaml"))

	// Emit .env.EXAMPLE from manifest if staged tree didn't ship one.
	example := filepath.Join(target, EnvExampleFilename)
	if _, err := os.Stat(example); os.IsNotExist(err) && len(mf.EnvRequires) > 0 {
		body := envTemplateFromManifest(mf)
		if err := os.WriteFile(example, []byte(body), 0o644); err != nil {
			return err
		}
	}

	if _, err := WriteManifest(target, mf); err != nil {
		return err
	}
	return nil
}
