package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/migrate.py cmd_migrate_xai + hermes_cli/xai_retirement.py (v0.23.6).
func init() {
	Register("migrate xai", cmdMigrateXAI)
}

const (
	xaiMigrationGuideURL = "https://docs.x.ai/developers/migration/may-15-retirement"
	xaiRetirementDate    = "May 15, 2026"
)

type xaiRetired struct{ replacement, reasoningEffort string }

var xaiRetiredModels = map[string]xaiRetired{
	"grok-4-0709":                 {"grok-4.3", ""},
	"grok-4-fast-reasoning":       {"grok-4.3", ""},
	"grok-4-fast-non-reasoning":   {"grok-4.3", "none"},
	"grok-4-1-fast-reasoning":     {"grok-4.3", ""},
	"grok-4-1-fast-non-reasoning": {"grok-4.3", "none"},
	"grok-code-fast-1":            {"grok-4.3", ""},
	"grok-3":                      {"grok-4.3", ""},
	"grok-imagine-image-pro":      {"grok-imagine-image-quality", ""},
}

type xaiIssue struct {
	path, current, replacement, reasoningEffort string
}

func xaiNormalize(id string) string {
	m := strings.ToLower(strings.TrimSpace(id))
	for _, p := range []string{"x-ai/", "xai/"} {
		if strings.HasPrefix(m, p) {
			return m[len(p):]
		}
	}
	return m
}

// findRetiredXAIRefs is xai_retirement.find_retired_xai_refs.
func findRetiredXAIRefs(cfg *pyval.Map) []xaiIssue {
	var issues []xaiIssue
	if cfg == nil {
		return nil
	}
	check := func(path string, model any) {
		s, ok := model.(string)
		if !ok || !strings.HasPrefix(xaiNormalize(s), "grok-") {
			return
		}
		if e, ok := xaiRetiredModels[xaiNormalize(s)]; ok {
			issues = append(issues, xaiIssue{path, s, e.replacement, e.reasoningEffort})
		}
	}
	section := func(keys ...string) *pyval.Map {
		var node any = cfg
		for _, k := range keys {
			m, ok := node.(*pyval.Map)
			if !ok {
				return nil
			}
			node, _ = m.Get(k)
		}
		m, _ := node.(*pyval.Map)
		return m
	}
	checkSection := func(keys ...string) {
		if s := section(keys...); s != nil {
			v, _ := s.Get("model")
			check(strings.Join(keys, ".")+".model", v)
		}
	}
	checkSection("principal")
	if aux := section("auxiliary"); aux != nil {
		for _, k := range aux.Keys {
			if slot, ok := aux.M[k].(*pyval.Map); ok {
				v, _ := slot.Get("model")
				check("auxiliary."+k+".model", v)
			}
		}
	}
	checkSection("delegation")
	checkSection("tts", "xai")
	checkSection("plugins", "image_gen", "xai")
	return issues
}

func formatXAIIssue(i xaiIssue) string {
	s := fmt.Sprintf("%s: %s → use %s", i.path, pyval.Repr(i.current), pyval.Repr(i.replacement))
	if i.reasoningEffort != "" {
		s += fmt.Sprintf(` (set reasoning_effort: "%s")`, i.reasoningEffort)
	}
	return s
}

func migrateFail(w io.Writer, msg string) int {
	fmt.Fprintf(w, "  %s %s\n", config.Color("✗", config.ColorRed), msg)
	return 1
}

func cmdMigrateXAI(c *Ctx) int {
	apply, _ := c.Args["apply"].(bool)
	noBackup, _ := c.Args["no_backup"].(bool)
	cfgPath := filepath.Join(home.Dir(), "config.yaml")
	cfg, _ := config.Load(cfgPath)
	issues := findRetiredXAIRefs(cfg)
	out := c.Stdout
	fmt.Fprintln(out)
	fmt.Fprintln(out, config.Color("◆ xAI Model Retirement Migration ("+xaiRetirementDate+")", config.ColorCyan, config.ColorBold))
	fmt.Fprintln(out)
	if len(issues) == 0 {
		fmt.Fprintf(out, "  %s No retired xAI models in config — nothing to migrate.\n", config.Color("✓", config.ColorGreen))
		return 0
	}
	fmt.Fprintf(out, "  Found %d retired xAI model reference(s):\n\n", len(issues))
	for _, i := range issues {
		fmt.Fprintf(out, "    %s %s\n", config.Color("⚠", config.ColorYellow), formatXAIIssue(i))
	}
	fmt.Fprintln(out)
	fmt.Fprintf(out, "    %s Migration guide: %s\n\n", config.Color("→", config.ColorCyan), xaiMigrationGuideURL)
	if !apply {
		fmt.Fprintln(out, config.Color("Dry-run mode — no changes written.", config.ColorDim))
		fmt.Fprintln(out, config.Color("Re-run with `hermes migrate xai --apply` to rewrite "+cfgPath+" in-place (backup created automatically).", config.ColorDim))
		return 0
	}
	if st, err := os.Stat(cfgPath); err != nil || st.IsDir() {
		return migrateFail(c.Stderr, fmt.Sprintf("Could not locate config.yaml (looked at: %s)", cfgPath))
	}
	changed, backup, resolved, err := applyXAIMigration(cfgPath, issues, !noBackup)
	if err != nil {
		return migrateFail(c.Stderr, "Migration failed: "+err.Error())
	}
	if !changed {
		fmt.Fprintf(out, "  %s No changes written.\n", config.Color("⚠", config.ColorYellow))
		return 0
	}
	if backup != "" {
		fmt.Fprintf(out, "  %s Backup: %s\n", config.Color("✓", config.ColorGreen), backup)
	}
	fmt.Fprintf(out, "  %s Updated %d slot(s) in %s\n\n", config.Color("✓", config.ColorGreen), resolved, cfgPath)
	fmt.Fprintln(out, config.Color("Run `hermes doctor` to confirm no retired xAI models remain.", config.ColorDim))
	return 0
}

// applyXAIMigration is xai_retirement.apply_migration: ruamel round-trip rewrite of the raw file.
func applyXAIMigration(path string, issues []xaiIssue, backup bool) (changed bool, backupPath string, resolved int, err error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return false, "", 0, err
	}
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))
	v, err := pyval.FromYAML(src)
	if err != nil {
		return false, "", 0, err
	}
	doc, ok := v.(*pyval.Map)
	if !ok || doc == nil {
		return false, "", 0, nil
	}
	for _, is := range issues {
		parts := strings.Split(is.path, ".")
		var node any = doc
		found := true
		for _, seg := range parts[:len(parts)-1] {
			m, ok := node.(*pyval.Map)
			if !ok {
				found = false
				break
			}
			if node, ok = m.Get(seg); !ok {
				found = false
				break
			}
		}
		parent, ok := node.(*pyval.Map)
		if !found || !ok {
			continue
		}
		parent.Set(parts[len(parts)-1], is.replacement)
		if is.reasoningEffort != "" {
			parent.Set("reasoning_effort", is.reasoningEffort)
		}
		resolved++
	}
	if resolved == 0 {
		return false, "", 0, nil
	}
	if backup {
		backupPath = backupConfig(path, "pre-migrate-xai")
	}
	if err := config.RequireReadable(path); err != nil {
		return false, "", 0, err
	}
	outBytes, err := config.RoundTripMerge(src, doc)
	if err != nil {
		return false, "", 0, err
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := config.WriteUserConfig(path, outBytes); err != nil {
		return false, "", 0, err
	}
	os.Chmod(path, mode)
	dropOtherAccess(path)
	return true, backupPath, resolved, nil
}

var configBackupLegacyGlobs = []string{"config.yaml.bak.[0-9]*", "config.yaml.corrupt.*.bak", "config.yaml.bak-pre-migrate-*"}

func listConfigBackups(cfgPath, reason string) []string {
	root := filepath.Join(filepath.Dir(cfgPath), "backups", "config")
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	prefix := filepath.Base(cfgPath) + "."
	if reason != "" {
		prefix += reason + "."
	}
	var out []string
	for _, e := range ents {
		p := filepath.Join(root, e.Name())
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && strings.HasPrefix(e.Name(), prefix) {
			out = append(out, p)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}

// backupConfig is config_backups.backup_config ("" when skipped or failed).
func backupConfig(cfgPath, reason string) string {
	const keep = 5
	st, err := os.Stat(cfgPath)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return ""
	}
	root := filepath.Join(filepath.Dir(cfgPath), "backups", "config")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return ""
	}
	for _, g := range configBackupLegacyGlobs {
		ms, _ := filepath.Glob(filepath.Join(filepath.Dir(cfgPath), g))
		for _, old := range ms {
			if li, err := os.Lstat(old); err != nil || !li.Mode().IsRegular() {
				continue
			}
			dest := filepath.Join(root, filepath.Base(old))
			if os.Rename(old, dest) == nil {
				home.SecureFile(dest)
			}
		}
	}
	for _, old := range listConfigBackups(cfgPath, "") {
		if li, err := os.Lstat(old); err == nil && li.Mode()&os.ModeSymlink == 0 {
			dropOtherAccess(old)
		}
	}
	existing := listConfigBackups(cfgPath, reason)
	cur, err := os.ReadFile(cfgPath)
	if err != nil {
		return ""
	}
	if len(existing) > 0 {
		if prev, err := os.ReadFile(existing[0]); err == nil && bytes.Equal(prev, cur) {
			return ""
		}
	}
	dest := filepath.Join(root, fmt.Sprintf("%s.%s.%s", filepath.Base(cfgPath), reason, time.Now().Format("20060102-150405")))
	if _, err := os.Lstat(dest); err == nil {
		return ""
	}
	if err := os.WriteFile(dest, cur, st.Mode().Perm()); err != nil {
		return ""
	}
	os.Chmod(dest, st.Mode().Perm())
	os.Chtimes(dest, st.ModTime(), st.ModTime())
	home.SecureFile(dest)
	all := append([]string{dest}, existing...)
	for i := keep; i < len(all); i++ {
		os.Remove(all[i])
	}
	return dest
}
