package slash

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// /bundles — official CLICommandsMixin._handle_bundles_command (list only; args ignored).

type slashBundle struct {
	Slug, Description, Name, Instruction string
	Skills                               []string
}

func bundlesDir() string {
	if o := os.Getenv("HERMES_BUNDLES_DIR"); o != "" {
		return o
	}
	return filepath.Join(home.Dir(), "skill-bundles")
}

func loadSlashBundle(path string) *slashBundle {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	v, err := pyval.FromYAML([]byte(strings.TrimPrefix(string(raw), "\ufeff")))
	if err != nil {
		return nil
	}
	m, ok := v.(*pyval.Map)
	if !ok {
		return nil
	}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	name := stem
	if s := strings.TrimSpace(pyval.Str(m.M["name"])); s != "" {
		name = s
	}
	if name == "" {
		return nil
	}
	rawSkills, ok := m.M["skills"].([]any)
	if !ok || len(rawSkills) == 0 {
		return nil
	}
	var skills []string
	for _, s := range rawSkills {
		if t := strings.TrimSpace(pyval.Str(s)); t != "" {
			skills = append(skills, t)
		}
	}
	if len(skills) == 0 {
		return nil
	}
	slug := slugifyBundle(name)
	if slug == "" {
		return nil
	}
	desc := strings.TrimSpace(pyval.Str(m.M["description"]))
	if desc == "" {
		desc = fmt.Sprintf("Load %d skills as a bundle", len(skills))
	}
	inst, _ := m.M["instruction"].(string)
	return &slashBundle{Slug: slug, Name: name, Instruction: inst, Description: desc, Skills: skills}
}

func slugifyBundle(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == ' ' || r == '_' || r == '-' {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return s
}

func listSlashBundles() []*slashBundle {
	return listBundlesAt(bundlesDir())
}

func FindBundle(profile, name string) *slashBundle {
	dir := filepath.Join(profile, "skill-bundles")
	if profile == home.Dir() {
		dir = bundlesDir()
	}
	for _, b := range listBundlesAt(dir) {
		if b.Slug == NormalizeName(name) {
			return b
		}
	}
	return nil
}

func listBundlesAt(dir string) []*slashBundle {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	bySlug := map[string]*slashBundle{}
	var files []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml") {
			files = append(files, filepath.Join(dir, n))
		}
	}
	sort.Strings(files)
	for _, f := range files {
		b := loadSlashBundle(f)
		if b == nil {
			continue
		}
		if _, dup := bySlug[b.Slug]; dup {
			continue
		}
		bySlug[b.Slug] = b
	}
	out := make([]*slashBundle, 0, len(bySlug))
	for _, b := range bySlug {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

func cmdBundles(_, _ string, _ *Env) Result {
	dir := bundlesDir()
	bundles := listSlashBundles()
	if len(bundles) == 0 {
		return textResult(fmt.Sprintf(
			"  No skill bundles installed.\n  Create one with: hermes bundles create <name> --skill <s1> --skill <s2>\n  Directory: %s\n",
			dir))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n  ▣ Skill Bundles (%d installed):\n", len(bundles))
	for _, info := range bundles {
		fmt.Fprintf(&b, "    /%-20s - %s (%d skills)\n", info.Slug, info.Description, len(info.Skills))
		for _, s := range info.Skills {
			fmt.Fprintf(&b, "        · %s\n", s)
		}
	}
	b.WriteString("\n  Invoke a bundle with /<slug>. Manage with `hermes bundles`.\n")
	return textResult(b.String())
}
