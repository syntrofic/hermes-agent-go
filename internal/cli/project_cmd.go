package cli

// The CLI, desktop RPCs and agent tools share a profile-local project store.
import (
	"fmt"
	"io"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/projects"
)

func init() {
	Register("project", projectHelp)
	for _, action := range []string{"create", "list", "ls", "show", "add-folder", "remove-folder", "rename", "set-primary", "use", "archive", "restore", "bind-board"} {
		Register("project "+action, cmdProject)
	}
}

func projectHelp(c *Ctx) int {
	root, err := Root()
	if err != nil {
		fmt.Fprintln(c.Stderr, "hermes: internal error:", err)
		return 1
	}
	for _, a := range root.Actions {
		if a.Kind == "_SubParsersAction" {
			if p := a.Subparser("project"); p != nil {
				io.WriteString(c.Stdout, p.FormatHelp())
				return 0
			}
		}
	}
	return 1
}

func projectFlag(p *projects.Project) string {
	if p.Archived {
		return " (archived)"
	}
	return ""
}
func printProject(w io.Writer, p *projects.Project) {
	fmt.Fprintf(w, "%s  [%s]%s\n  name:    %s\n", p.Slug, p.ID, projectFlag(p), p.Name)
	for _, f := range []struct {
		label string
		val   *string
	}{{"about", p.Description}, {"board", p.Board}, {"primary", p.Primary}} {
		if f.val != nil && *f.val != "" {
			fmt.Fprintf(w, "  %-9s%s\n", f.label+":", *f.val)
		}
	}
	if len(p.Folders) == 0 {
		return
	}
	fmt.Fprintln(w, "  folders:")
	for _, f := range p.Folders {
		mark, label := " ", ""
		if f.Primary {
			mark = "*"
		}
		if f.Label != nil && *f.Label != "" {
			label = " (" + *f.Label + ")"
		}
		fmt.Fprintf(w, "    %s %s%s\n", mark, f.Path, label)
	}
}

func cmdProject(c *Ctx) int {
	_ = home.EnsureSkeleton()
	fail := func(err error) int { fmt.Fprintln(c.Stderr, "project:", err); return 2 }
	missing := func(message string) int { fmt.Fprintln(c.Stderr, "project:", message); return 1 }
	done := func(message string, err error) int {
		if err != nil {
			return fail(err)
		}
		fmt.Fprintln(c.Stdout, message)
		return 0
	}
	opt := func(key string) *string {
		v, ok := c.Args[key].(string)
		if !ok {
			return nil
		}
		return &v
	}
	s, err := projects.Open(home.Dir())
	if err != nil {
		return fail(err)
	}
	defer s.Close()
	action := strArg(c, "project_action")
	ref := strArg(c, "project")
	name, board, path := strArg(c, "name"), strArg(c, "board"), strArg(c, "path")
	switch action {
	case "create":
		id, err := s.Create(projects.CreateOptions{
			Name: name, Slug: strArg(c, "slug"), Folders: listArgStrings(c, "folders"),
			Primary: strArg(c, "primary"), Board: board, Description: opt("description"), Icon: opt("icon"), Color: opt("color"),
		})
		if err != nil {
			return fail(err)
		}
		if boolArg(c, "use") {
			if err = s.SetActive(id); err != nil {
				return fail(err)
			}
		}
		p, err := s.Get(id)
		if err != nil {
			return fail(err)
		}
		if p == nil {
			return fail(fmt.Errorf("vanished after create"))
		}
		fmt.Fprintf(c.Stdout, "Created project %s (%s)\n", p.Slug, id)
		printProject(c.Stdout, p)
		return 0
	case "list", "ls":
		active, err := s.ActiveID()
		if err != nil {
			return fail(err)
		}
		ps, err := s.List(boolArg(c, "include_archived"))
		if err != nil {
			return fail(err)
		}
		if len(ps) == 0 {
			return done("No projects yet. Create one with `hermes project create <name>`.", nil)
		}
		for _, p := range ps {
			mark := " "
			if p.ID == active {
				mark = "*"
			}
			fmt.Fprintf(c.Stdout, "%s %-24s %s%s  [%d folder(s)]\n", mark, p.Slug, p.Name, projectFlag(&p), len(p.Folders))
		}
		return 0
	case "use":
		if ref == "" {
			return done("Cleared active project", s.SetActive(""))
		}
	}
	p, err := s.Get(ref)
	if err != nil {
		return fail(err)
	}
	if p == nil {
		return missing("no such project: " + ref)
	}
	switch action {
	case "show":
		printProject(c.Stdout, p)
		return 0
	case "add-folder":
		norm, err := s.AddFolder(p.ID, path, opt("label"), boolArg(c, "primary"))
		return done("Added "+norm+" to "+p.Slug, err)
	case "remove-folder":
		ok, err := s.RemoveFolder(p.ID, path)
		if err == nil && !ok {
			return missing("folder not in project: " + path)
		}
		return done("Removed "+path+" from "+p.Slug, err)
	case "rename":
		_, err := s.Update(p.ID, projects.UpdateOptions{Name: &name})
		return done("Renamed "+p.Slug+" -> "+name, err)
	case "set-primary":
		ok, err := s.SetPrimary(p.ID, path)
		if err == nil && !ok {
			return missing(fmt.Sprintf("'%s' is not a folder of %s; add it first with `hermes project add-folder`.", path, p.Slug))
		}
		return done("Set primary of "+p.Slug+" -> "+path, err)
	case "use":
		return done("Active project: "+p.Slug, s.SetActive(p.ID))
	case "archive", "restore":
		_, err := s.Archive(p.ID, action == "archive")
		if action == "archive" {
			return done("Archived "+p.Slug, err)
		}
		return done("Restored "+p.Slug, err)
	case "bind-board":
		if _, err = s.Update(p.ID, projects.UpdateOptions{Board: &board}); err != nil {
			return fail(err)
		}
		if strings.TrimSpace(board) == "" {
			return done("Unbound board from "+p.Slug, nil)
		}
		if p.Primary != nil && *p.Primary != "" {
			slug, err := kanban.NormalizeSlug(board)
			if err == nil && slug != "" && (slug == kanban.DefaultBoard || kanban.BoardExists(slug)) {
				_, _ = kanban.WriteBoardMetadata(slug, kanban.MetaPatch{DefaultWorkdir: p.Primary})
			}
		}
		return done("Bound "+p.Slug+" -> board "+board, nil)
	}
	fmt.Fprintln(c.Stderr, "Unknown project action:", action)
	return 1
}
