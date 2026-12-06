package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
)

// Official hermes_cli/bundles.py + agent/skill_bundles.py (v0.23.6).
func init() {
	for _, p := range []string{"bundles", "bundles list", "bundles show", "bundles create", "bundles delete", "bundles reload"} {
		Register(p, cmdBundles)
	}
}

type skillBundle struct {
	Name, Slug, Path, Description, Instruction string
	Skills                                     []string
}

var (
	skillInvalidChars = regexp.MustCompile(`[^\p{L}\p{N}_-]`)
	skillMultiHyphen  = regexp.MustCompile(`-{2,}`)
)

// slugifySkillName is agent.skill_commands.slugify_skill_name.
func slugifySkillName(name string) string {
	cmd := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(name), " ", "-"), "_", "-")
	cmd = skillInvalidChars.ReplaceAllString(cmd, "")
	return strings.Trim(skillMultiHyphen.ReplaceAllString(cmd, "-"), "-")
}

func bundlesDir() string {
	if o := os.Getenv("HERMES_BUNDLES_DIR"); o != "" {
		return expandUser(o)
	}
	return filepath.Join(home.Dir(), "skill-bundles")
}

func expandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return h + p[1:]
		}
	}
	return p
}

func bundleFiles() []string {
	base := bundlesDir()
	var out []string
	for _, ext := range []string{"*.yaml", "*.yml"} {
		m, _ := filepath.Glob(filepath.Join(base, ext))
		sort.Strings(m)
		out = append(out, m...)
	}
	return out
}

func loadBundleFile(path string) *skillBundle {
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
	if pyTruthy(m.M["name"]) {
		name = pyval.Str(m.M["name"])
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	rawSkills := m.M["skills"]
	if !pyTruthy(rawSkills) {
		return nil
	}
	l, ok := rawSkills.([]any)
	if !ok {
		return nil
	}
	var skills []string
	for _, s := range l {
		if t := strings.TrimSpace(pyval.Str(s)); t != "" {
			skills = append(skills, t)
		}
	}
	if len(skills) == 0 {
		return nil
	}
	slug := slugifySkillName(name)
	if slug == "" {
		return nil
	}
	desc := ""
	if pyTruthy(m.M["description"]) {
		desc = strings.TrimSpace(pyval.Str(m.M["description"]))
	}
	if desc == "" {
		desc = fmt.Sprintf("Load %d skills as a bundle", len(skills))
	}
	instr := ""
	if pyTruthy(m.M["instruction"]) {
		instr = strings.TrimSpace(pyval.Str(m.M["instruction"]))
	}
	return &skillBundle{Name: name, Slug: slug, Path: path, Description: desc, Instruction: instr, Skills: skills}
}

// scanBundles is skill_bundles.scan_bundles: slug -> bundle, first file (alphabetical) wins.
func scanBundles() map[string]*skillBundle {
	out := map[string]*skillBundle{}
	for _, f := range bundleFiles() {
		b := loadBundleFile(f)
		if b == nil {
			continue
		}
		if _, dup := out[b.Slug]; dup {
			continue
		}
		out[b.Slug] = b
	}
	return out
}

func sortedBundles(m map[string]*skillBundle) []*skillBundle {
	out := make([]*skillBundle, 0, len(m))
	for _, b := range m {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

func richOut(w io.Writer, markup string) { fmt.Fprint(w, rich.Print(markup, rich.Width())) }


func cmdBundles(c *Ctx) int {
	action := strArg(c, "bundles_action")
	w := c.Stdout
	switch action {
	case "", "list":
		bundles := sortedBundles(scanBundles())
		if len(bundles) == 0 {
			richOut(w, fmt.Sprintf("[dim]No bundles installed yet. Create one with:\n  hermes bundles create <name> --skill skill1 --skill skill2[/]\nBundles directory: [bold]%s[/]", bundlesDir()))
			return 0
		}
		t := &rich.Table{Title: fmt.Sprintf("Skill Bundles (%d)", len(bundles)), Columns: []rich.Column{
			{Header: "Command", Style: "bold cyan"}, {Header: "Name", Style: "bold"},
			{Header: "Skills", Justify: "right"}, {Header: "Description"}}}
		for _, b := range bundles {
			t.Rows = append(t.Rows, []string{"/" + b.Slug, b.Name, fmt.Sprint(len(b.Skills)), b.Description})
		}
		fmt.Fprint(w, t.Render(rich.Width()))
		richOut(w, fmt.Sprintf("\n[dim]Bundles directory: %s[/]", bundlesDir()))
	case "show":
		name := strArg(c, "name")
		b := scanBundles()[slugifySkillName(name)]
		if b == nil {
			richOut(w, fmt.Sprintf("[bold red]Bundle %s not found.[/]", pyval.Repr(name)))
			return 1
		}
		richOut(w, fmt.Sprintf("[bold cyan]/%s[/]  [bold]%s[/]", b.Slug, b.Name))
		if b.Description != "" {
			richOut(w, "  "+b.Description)
		}
		richOut(w, fmt.Sprintf("  [dim]File: %s[/]", b.Path))
		richOut(w, fmt.Sprintf("  [bold]Skills (%d):[/]", len(b.Skills)))
		for _, s := range b.Skills {
			richOut(w, "    - "+s)
		}
		if b.Instruction != "" {
			richOut(w, "  [bold]Instruction:[/]\n    "+b.Instruction)
		}
	case "create":
		return bundlesCreate(c)
	case "delete":
		name := strArg(c, "name")
		slug := slugifySkillName(name)
		if slug == "" {
			fmt.Fprintf(c.Stderr, "ValueError: Bundle name %s normalizes to an empty slug\n", pyval.Repr(name))
			return 1
		}
		path := filepath.Join(bundlesDir(), slug+".yaml")
		if _, err := os.Stat(path); err != nil {
			richOut(w, fmt.Sprintf("[bold red]No bundle at %s[/]", path))
			return 1
		}
		os.Remove(path)
		richOut(w, fmt.Sprintf("[bold green]Deleted bundle:[/] %s", path))
	case "reload":
		// The CLI scans once at parser build time, so a reload in the same process diffs the
		// same snapshot: only edits made in between show up.
		total := len(scanBundles())
		richOut(w, fmt.Sprintf("[dim]No changes. %d bundle(s) loaded.[/]", total))
	}
	return 0
}

func bundlesCreate(c *Ctx) int {
	w := c.Stdout
	name := strArg(c, "name")
	skills := listArgStrings(c, "skill")
	if len(skills) == 0 {
		richOut(w, "[dim]No skills passed via --skill. Enter one skill name per line.\nSubmit an empty line to finish.[/]")
		rd := bufio.NewReader(c.Stdin)
		for {
			fmt.Fprint(w, "skill> ")
			line, err := rd.ReadString('\n')
			if err != nil && line == "" {
				richOut(w, "\n[yellow]Cancelled.[/]")
				return 1
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			skills = append(skills, line)
		}
	}
	if len(skills) == 0 {
		richOut(w, "[bold red]A bundle must reference at least one skill.[/]")
		return 1
	}
	name = strings.TrimSpace(name)
	if name == "" {
		richOut(w, "[bold red]Bundle name is required[/]")
		return 1
	}
	var cleaned []any
	for _, s := range skills {
		if t := strings.TrimSpace(s); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	if len(cleaned) == 0 {
		richOut(w, "[bold red]Bundle must reference at least one skill[/]")
		return 1
	}
	slug := slugifySkillName(name)
	if slug == "" {
		richOut(w, fmt.Sprintf("[bold red]Bundle name %s normalizes to an empty slug[/]", pyval.Repr(name)))
		return 1
	}
	path := filepath.Join(bundlesDir(), slug+".yaml")
	if _, err := os.Stat(path); err == nil && !boolArg(c, "force") {
		richOut(w, fmt.Sprintf("[bold red]Bundle already exists at %s[/]\n[dim]Pass --force to overwrite.[/]", path))
		return 1
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	payload := pyval.NewMap()
	payload.Set("name", name)
	payload.Set("skills", cleaned)
	if d := strArg(c, "description"); d != "" {
		payload.Set("description", d)
	}
	if i := strArg(c, "instruction"); i != "" {
		payload.Set("instruction", i)
	}
	if err := atomicWriteFilePreserve(path, []byte(pyval.YAMLDump(payload)+"\n")); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	richOut(w, fmt.Sprintf("[bold green]Created bundle:[/] %s", path))
	if b := scanBundles()[slugifySkillName(name)]; b != nil {
		richOut(w, fmt.Sprintf("  Invoke with: [bold cyan]/%s[/]  (loads %d skills)", b.Slug, len(b.Skills)))
	}
	return 0
}

// atomicWriteFilePreserve is utils.atomic_write_text(preserve_mode=True): an existing file keeps
// its bits; a new one gets 0644 (umask 022).
func atomicWriteFilePreserve(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp_*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	os.Chmod(tmp, mode)
	return os.Rename(tmp, path)
}
