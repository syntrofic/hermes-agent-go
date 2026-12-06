package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

// Official hermes_cli/main_agent_cmds.py cmd_skills + hermes_cli/skills_hub.py skills_command.
func init() {
	Register("skills", skillsHandler(cmdSkillsUsage))
	Register("skills trust", skillsHandler(cmdSkillsTrust))
	Register("skills untrust", skillsHandler(cmdSkillsTrust))
	Register("skills tap", skillsHandler(cmdSkillsTap))
	Register("skills tap list", skillsHandler(cmdSkillsTap))
	Register("skills tap add", skillsHandler(cmdSkillsTap))
	Register("skills tap remove", skillsHandler(cmdSkillsTap))
	Register("skills snapshot", skillsHandler(cmdSkillsSnapshotUsage))
	Register("skills snapshot export", skillsHandler(cmdSkillsSnapshotExport))
}

// skillsHandler runs official CLI startup's home skeleton (ensure_hermes_home) first.
func skillsHandler(h Handler) Handler {
	return func(c *Ctx) int {
		if err := home.EnsureSkeleton(); err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		return h(c)
	}
}

// hubPrint is the hub module's Console.print (wrapped at the console width).
func hubPrint(w io.Writer, markup string) { fmt.Fprint(w, rich.Print(markup, rich.Width())) }

// hubPrintError is _print_error: one unwrapped (soft_wrap) line.
func hubPrintError(w io.Writer, msg string) {
	fmt.Fprint(w, rich.Print("[bold red]Error:[/] "+msg+"\n", 1<<20))
}

func cmdSkillsUsage(c *Ctx) int {
	hubPrint(c.Stdout, "Usage: hermes skills [browse|search|install|inspect|list|list-modified|diff|check|update|audit|uninstall|reset|opt-out|opt-in|publish|snapshot|tap]\n")
	hubPrint(c.Stdout, "Run 'hermes skills <command> --help' for details.\n")
	return 0
}

func cmdSkillsTrust(c *Ctx) int {
	action := strArg(c, "skills_action")
	w := c.Stdout
	var root string
	if raw := strArg(c, "path"); raw != "" {
		root = skills.PyResolve(raw)
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			fmt.Fprintf(w, "Not a directory: %s\n", root)
			return 0
		}
	} else {
		root = skills.FindProjectRoot()
		if root == "" {
			fmt.Fprintln(w, "Not inside a git checkout. Run from a project directory or pass the project root path explicitly.")
			return 0
		}
	}
	if err := home.EnsureSkeleton(); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	sc, ok := cfg.M["skills"].(*pyval.Map)
	if !ok {
		if _, has := cfg.M["skills"]; !has {
			sc = pyval.NewMap()
			cfg.Set("skills", sc)
		} else {
			// Official config.setdefault returns the non-dict value and .get() raises.
			fmt.Fprintf(c.Stderr, "AttributeError: '%s' object has no attribute 'get'\n", pyTypeName(cfg.M["skills"]))
			return 1
		}
	}
	var trusted []any
	switch v := sc.M["trusted_project_dirs"].(type) {
	case nil:
	case []any:
		trusted = v
	case string:
		if v != "" {
			trusted = []any{v}
		}
	default:
		if pyTruthy(v) {
			trusted = []any{v}
		}
	}
	strs := make([]any, len(trusted))
	for i, t := range trusted {
		strs[i] = pyval.Str(t)
	}
	same := func(t any) bool { return skills.PyResolve(t.(string)) == root }
	if action == "untrust" {
		kept := []any{}
		for _, t := range strs {
			if !same(t) {
				kept = append(kept, t)
			}
		}
		if len(kept) == len(strs) {
			fmt.Fprintf(w, "%s was not trusted.\n", root)
			return 0
		}
		sc.Set("trusted_project_dirs", kept)
		if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Fprintf(w, "Untrusted: %s\n", root)
		fmt.Fprintln(w, "Project skills from this repo will no longer load.")
		return 0
	}
	already := false
	for _, t := range strs {
		if same(t) {
			already = true
		}
	}
	if already {
		fmt.Fprintf(w, "Already trusted: %s\n", root)
	} else {
		sc.Set("trusted_project_dirs", append(strs, root))
		if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Fprintf(w, "Trusted: %s\n", root)
	}
	count := 0
	for _, d := range skills.CandidateProjectSkillsDirs(root) {
		count += len(skills.IterSkillIndexFiles(d))
	}
	if count > 0 {
		fmt.Fprintf(w, "%d project skill(s) will load in sessions started inside this repo (they take precedence over same-named profile skills).\n", count)
	} else {
		fmt.Fprintln(w, "No project skills found yet — add them under .hermes/skills or .agents/skills.")
	}
	return 0
}



func cmdSkillsTap(c *Ctx) int {
	w := c.Stdout
	action := strArg(c, "tap_action")
	if action == "" {
		hubPrint(w, "Usage: hermes skills tap [list|add|remove]\n")
		return 0
	}
	mgr := skills.NewTaps()
	switch action {
	case "list":
		taps := mgr.List()
		if len(taps) == 0 {
			hubPrint(w, "[dim]No custom taps configured. Using default sources only.[/]\n")
			return 0
		}
		t := &rich.Table{Title: "Configured Taps", Columns: []rich.Column{
			{Header: "Repo", Style: "bold cyan"}, {Header: "Path", Style: "dim"}}}
		for _, x := range taps {
			m, _ := x.(*pyval.Map)
			if m == nil {
				m = pyval.NewMap()
			}
			label := "unknown"
			for _, k := range []string{"repo", "name"} {
				if v, ok := m.M[k]; ok && pyTruthy(v) {
					label = pyval.Str(v)
					break
				}
			}
			if label == "unknown" {
				if v, ok := m.M["path"]; ok {
					label = pyval.Str(v)
				}
			}
			path := "skills/"
			if v, ok := m.M["path"]; ok {
				path = pyval.Str(v)
			}
			t.Rows = append(t.Rows, []string{label, path})
		}
		fmt.Fprint(w, t.Render(rich.Width()))
		fmt.Fprintln(w)
	case "add", "remove":
		repo := strArg(c, "repo")
		if repo == "" {
			repo = strArg(c, "name")
		}
		if repo == "" {
			hubPrintError(w, fmt.Sprintf("Repo required. Usage: hermes skills tap %s owner/repo", action))
			return 0
		}
		var ok bool
		var err error
		if action == "add" {
			ok, err = mgr.Add(repo, "skills/")
		} else {
			ok, err = mgr.Remove(repo)
		}
		if err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		switch {
		case action == "add" && ok:
			hubPrint(w, "[bold green]Added tap:[/] "+repo+"\n")
		case action == "add":
			hubPrint(w, "[yellow]Tap already exists:[/] "+repo+"\n")
		case ok:
			hubPrint(w, "[bold green]Removed tap:[/] "+repo+"\n")
		default:
			hubPrint(w, "[bold red]Error:[/] Tap not found: "+repo+"\n")
		}
	}
	return 0
}

func cmdSkillsSnapshotUsage(c *Ctx) int {
	hubPrint(c.Stdout, "Usage: hermes skills snapshot [export|import]\n")
	return 0
}


func cmdSkillsSnapshotExport(c *Ctx) int {
	installed := skills.NewLockFile().ListInstalled()
	taps := skills.NewTaps().List()
	rows := []any{}
	for _, e := range installed {
		r := pyval.NewMap()
		r.Set("name", e.Name)
		r.Set("source", pyStrOr(e.M, "source", ""))
		r.Set("identifier", pyStrOr(e.M, "identifier", ""))
		ip := pyval.Str(pyStrOr(e.M, "install_path", ""))
		cat := ""
		if containsRune(ip, '/') {
			cat = filepath.Dir(ip)
		}
		r.Set("category", cat)
		rows = append(rows, r)
	}
	snap := pyval.NewMap()
	snap.Set("hermes_version", "0.1.0")
	snap.Set("exported_at", skills.PyIsoNow())
	snap.Set("skills", rows)
	if taps == nil {
		taps = []any{}
	}
	snap.Set("taps", taps)
	payload := skills.PyJSONIndent(snap, 2, false) + "\n"
	out := strArg(c, "output")
	if out == "-" {
		io.WriteString(c.Stdout, payload)
		return 0
	}
	if err := os.WriteFile(out, []byte(payload), 0o644); err != nil {
		fmt.Fprintf(c.Stderr, "%s\n", pyOSError(err))
		return 1
	}
	hubPrint(c.Stdout, "[bold green]Snapshot exported:[/] "+filepath.Clean(out))
	hubPrint(c.Stdout, fmt.Sprintf("[dim]%d skill(s), %d tap(s)[/]\n", len(installed), len(taps)))
	return 0
}

func pyStrOr(m *pyval.Map, k string, def any) any {
	if v, ok := m.M[k]; ok {
		return v
	}
	return def
}

func containsRune(s string, r rune) bool {
	for _, x := range s {
		if x == r {
			return true
		}
	}
	return false
}

func pyOSError(err error) string {
	if pe, ok := err.(*os.PathError); ok {
		if os.IsNotExist(pe.Err) {
			return fmt.Sprintf("FileNotFoundError: [Errno 2] No such file or directory: %s", pyval.Repr(pe.Path))
		}
		if os.IsPermission(pe.Err) {
			return fmt.Sprintf("PermissionError: [Errno 13] Permission denied: %s", pyval.Repr(pe.Path))
		}
	}
	return "OSError: " + err.Error()
}

