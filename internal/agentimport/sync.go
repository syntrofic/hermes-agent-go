package agentimport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func secretFile(name string) bool {
	return name == ".credentials.json" || name == "auth.json" || name == "credentials.json"
}

func treeFiles(root string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && !secretFile(d.Name()) {
			out = append(out, p)
		}
		return nil
	})
	// WalkDir orders path components, as pathlib.Path does.
	return out
}
func digest(root string, files []string) string {
	h := sha256.New()
	for _, p := range files {
		if !regular(p) || secretFile(filepath.Base(p)) {
			continue
		}
		name, _ := filepath.Rel(root, p)
		sum := "unreadable"
		if f, e := os.Open(p); e == nil {
			inner := sha256.New()
			if _, err := io.Copy(inner, f); err == nil {
				sum = hex.EncodeToString(inner.Sum(nil))
			}
			f.Close()
		}
		fmt.Fprintf(h, "%s\x00%s\x00", filepath.ToSlash(name), sum)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func skillDigest(root string) string { return digest(root, treeFiles(root)) }
func sourceDigest(agent, root string) string {
	file := func(name string) string { return filepath.Join(root, name) }
	var paths []string
	switch agent {
	case "claude-code":
		paths = []string{file("CLAUDE.md"), file("settings.json"), file("../.claude.json")}
	case "cursor":
		paths = []string{file("AGENTS.md"), file("mcp.json")}
		paths = append(paths, markdownFiles(file("rules"), true)...)
	case "codex":
		paths = []string{file("AGENTS.md"), file("config.toml")}
		paths = append(paths, markdownFiles(file("memories"), false)...)
	}
	return digest(root, append(paths, treeFiles(file("skills"))...))
}

func skillDirs(root string, recursive bool) []string {
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() || p == root {
			return nil
		}
		if regular(filepath.Join(p, "SKILL.md")) {
			dirs = append(dirs, p)
			return filepath.SkipDir
		}
		if !recursive {
			return filepath.SkipDir
		}
		return nil
	})
	sort.Strings(dirs)
	return dirs
}

func copyTree(src, dest string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if p == src {
			return nil
		}
		rel, e := filepath.Rel(src, p)
		if e != nil {
			return e
		}
		path := filepath.Join(dest, rel)
		if d.IsDir() {
			return os.Mkdir(path, 0700)
		}
		if !d.Type().IsRegular() || secretFile(d.Name()) {
			return nil
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		r, e := os.Open(p)
		if e != nil {
			return e
		}
		defer r.Close()
		w, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600|st.Mode().Perm()&0100)
		if e != nil {
			return e
		}
		_, e = io.Copy(w, r)
		if e == nil {
			e = w.Sync()
		}
		if closeErr := w.Close(); e == nil {
			e = closeErr
		}
		return e
	})
}
func installSkill(src, dest string) error {
	parent := filepath.Dir(dest)
	if e := os.MkdirAll(parent, 0700); e != nil {
		return e
	}
	work, e := os.MkdirTemp(parent, ".importing-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(work)
	stage := filepath.Join(work, "new")
	if e = os.Mkdir(stage, 0700); e != nil {
		return e
	}
	if e = copyTree(src, stage); e != nil {
		return fmt.Errorf("Could not copy skill directory: %w", e)
	}
	previous := work + ".previous"
	replaced := dir(dest)
	if replaced {
		if e = os.Rename(dest, previous); e != nil {
			return e
		}
	}
	if e = os.Rename(stage, dest); e != nil {
		if replaced {
			if backupErr := os.Rename(previous, dest); backupErr != nil {
				return errors.Join(e, backupErr)
			}
		}
		return e
	}
	if replaced {
		return os.RemoveAll(previous)
	}
	return nil
}

func (a *importer) skills() {
	root := filepath.Join(a.Source, "skills")
	if !dir(root) {
		a.skip("skills", "No skills directory found")
		return
	}
	dirs := skillDirs(root, a.Agent == "cursor")
	if len(dirs) == 0 {
		a.skip("skills", "No skills with SKILL.md found")
		return
	}
	planned := map[string]bool{}
	for _, src := range dirs {
		name := filepath.Base(src)
		dest, e := target(a.Home, filepath.Join("skills", a.Agent+"-imports", name))
		if e != nil {
			a.record("skill", "", "error", e.Error())
			continue
		}
		if planned[name] {
			a.record("skill", dest, "conflict", "Duplicate skill name in source tree — already imported from another folder")
			continue
		}
		planned[name] = true
		if dir(dest) && !a.Overwrite {
			expected, owned := a.managed[name]
			if !owned {
				a.record("skill", dest, "conflict", "Destination skill already exists")
				continue
			}
			if expected != "" && skillDigest(dest) != expected {
				a.record("skill", dest, "conflict", "Imported skill was modified locally — not refreshed")
				continue
			}
		}
		if !dir(dest) {
			categories, _ := os.ReadDir(filepath.Join(a.Home, "skills"))
			first, same := "", ""
			for _, d := range categories {
				if !d.IsDir() {
					continue
				}
				twin := filepath.Join(a.Home, "skills", d.Name(), name)
				if !dir(twin) || !regular(filepath.Join(twin, "SKILL.md")) {
					continue
				}
				if first == "" {
					first = d.Name()
				}
				if skillDigest(twin) == skillDigest(src) {
					same = d.Name()
					break
				}
			}
			if same != "" {
				a.skip("skill", "Already imported under "+same)
				continue
			}
			if first != "" && !a.Overwrite {
				a.record("skill", dest, "conflict", "Name already exists under "+first+" with different content")
				continue
			}
		}
		a.apply("skill", dest, func() error { return installSkill(src, dest) })
	}
}

func manifest(home string) obj {
	var m obj
	if raw, e := read(filepath.Join(home, "import-sync.json")); e == nil && json.Unmarshal(raw, &m) == nil && sub(m, "agents") != nil {
		return m
	}
	return obj{"version": 1, "agents": obj{}}
}
func managedSkills(entry obj) map[string]string {
	m := map[string]string{}
	for _, name := range texts(entry["imported_skills"]) {
		m[name] = ""
	}
	for k, v := range sub(entry, "imported_skills") {
		m[k] = str(v)
	}
	return m
}
func (o Options) register(r report, refresh bool) error {
	m := manifest(o.Home)
	entry := child(sub(m, "agents"), o.Agent)
	skills := managedSkills(entry)
	for _, i := range r.Items {
		if i.Kind == "skill" && i.Status == "imported" {
			skills[filepath.Base(i.Destination)] = skillDigest(i.Destination)
		}
	}
	entry["source"] = o.Source
	entry["last_import"] = time.Now().Unix()
	entry["overwrite"] = o.Overwrite
	entry["imported_skills"] = skills
	if refresh || entry["digest"] == nil {
		entry["digest"] = sourceDigest(o.Agent, o.Source)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return write(o.Home, "import-sync.json", append(b, '\n'))
}

func (o Options) syncAgents() int {
	agents := sub(manifest(o.Home), "agents")
	fmt.Fprintln(o.Out)
	if len(agents) == 0 {
		o.info("No import sources registered yet.")
		o.info("Run 'hermes import-agent' first — successful imports are registered for sync automatically.")
		return 0
	}
	o.header("Import Sync")
	synced, unchanged, failed := 0, 0, 0
	for _, name := range keys(agents) {
		entry := sub(agents, name)
		src := str(entry["source"])
		if src == "" || defaultDir[name] == "" {
			continue
		}
		if !dir(src) {
			o.info(fmt.Sprintf("%s: source %s no longer exists — skipped", name, src))
			continue
		}
		if sourceDigest(name, src) == entry["digest"] {
			o.info(name + ": unchanged since last import")
			unchanged++
			continue
		}
		suffix := " — re-importing"
		if o.DryRun {
			suffix = " (dry run)"
		}
		o.info(name + ": changes detected in " + src + suffix)
		opts := o
		opts.Source = src
		opts.Agent = name
		opts.Overwrite, _ = entry["overwrite"].(bool)
		a := importer{Options: opts, managed: managedSkills(entry), execute: !o.DryRun}
		report := a.run()
		o.printReport(report, o.DryRun)
		if report.Counts["error"] > 0 {
			failed++
		}
		if !o.DryRun {
			if err := opts.register(report, report.Counts["error"] == 0); err != nil {
				o.problem("Could not update import sync manifest: " + err.Error())
				failed++
			}
		}
		synced++
	}
	fmt.Fprintln(o.Out)
	if synced == 0 && failed == 0 {
		o.success(fmt.Sprintf("All %d source(s) already up to date.", unchanged))
		return 0
	}
	parts := []string{fmt.Sprintf("%d synced", synced)}
	if unchanged > 0 {
		parts = append(parts, fmt.Sprintf("%d unchanged", unchanged))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	o.success("Sync complete: " + strings.Join(parts, ", ") + ".")
	return 0
}
