package tools

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/projects"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

// ProjectMover returns true for an immediate move, "pending" for a move at
// turn end, or false if this desktop does not own taskID.
type ProjectMover func(taskID, path, name string) (any, error)

func projectFailure(msg string) string {
	obj := pyval.NewMap()
	obj.Set("success", false)
	obj.Set("error", msg)
	return skills.PyJSONCompact(obj, true)
}
func projectFields(p *projects.Project, success bool) *pyval.Map {
	obj := pyval.NewMap()
	if success {
		obj.Set("success", true)
	}
	obj.Set("id", p.ID)
	obj.Set("slug", p.Slug)
	obj.Set("name", p.Name)
	obj.Set("primary_path", nil)
	if primary := p.PrimaryPath(); primary != "" {
		obj.Set("primary_path", primary)
	}
	return obj
}

func DesktopProject(args map[string]any, env Env) string {
	action := strings.TrimSpace(argString(args, "action", ""))
	name := argString(args, "name", "")
	switch action {
	case "list", "switch":
	case "create":
		name = strings.TrimSpace(name)
		if name == "" {
			return projectFailure("name is required")
		}
	default:
		return projectFailure("action must be one of: create, switch, list.")
	}
	dir := env.HermesHome
	if dir == "" {
		dir = home.Dir()
	}
	s, err := projects.Open(dir)
	if err != nil {
		return projectFailure(err.Error())
	}
	defer s.Close()
	if action == "list" {
		return listDesktopProjects(s, env)
	}
	if action == "switch" {
		p, err := s.Resolve(name)
		if err != nil {
			return projectFailure(err.Error())
		}
		if p == nil {
			return projectFailure("no project matching '" + name + "'")
		}
		return activateDesktopProject(s, p, env)
	}
	path := strings.TrimSpace(argString(args, "path", ""))
	if path != "" {
		path = expandPath(path, env.Cwd, env.Home)
		p, err := s.ByPrimaryPath(path, false)
		if err != nil {
			return projectFailure(err.Error())
		}
		if p != nil {
			return skills.PyJSONCompact(projectFields(p, true), true)
		}
	}
	id, err := s.Create(projects.CreateOptions{Name: name, Primary: path})
	if err != nil {
		return projectFailure(err.Error())
	}
	p, err := s.Get(id)
	if err != nil {
		return projectFailure(err.Error())
	}
	if p == nil {
		return projectFailure("project vanished after create")
	}
	return skills.PyJSONCompact(projectFields(p, true), true)
}

func listDesktopProjects(s *projects.Store, env Env) string {
	var active string
	if env.ProjectWorkspace != nil && env.TaskID != "" {
		p, err := s.ForPath(*env.ProjectWorkspace, false)
		if err != nil {
			return projectFailure(err.Error())
		}
		if p != nil {
			active = p.ID
		}
	} else {
		id, err := s.ActiveID()
		if err != nil {
			return projectFailure(err.Error())
		}
		active = id
	}
	all, err := s.List(false)
	if err != nil {
		return projectFailure(err.Error())
	}
	rows := []any{}
	for _, p := range all {
		row := projectFields(&p, false)
		row.Set("active", p.ID == active)
		rows = append(rows, row)
	}
	obj := pyval.NewMap()
	obj.Set("active_id", nil)
	if active != "" {
		obj.Set("active_id", active)
	}
	obj.Set("projects", rows)
	return skills.PyJSONCompact(obj, true)
}

func moveProject(p *projects.Project, env Env) (any, string) {
	primary := p.PrimaryPath()
	switch {
	case primary == "":
		return false, "project has no folder"
	case env.TaskID == "":
		return false, "no calling session"
	case env.MoveProject == nil:
		return false, "no live GUI session to move (CLI/messaging): only the active project changed"
	}
	moved, err := env.MoveProject(env.TaskID, primary, p.Name)
	if err != nil {
		return false, "workspace move failed: " + err.Error()
	}
	if moved == false {
		return false, "no live GUI session owns this task"
	}
	if moved == "pending" {
		return moved, ""
	}
	return true, ""
}

func activateDesktopProject(s *projects.Store, p *projects.Project, env Env) string {
	obj := projectFields(p, true)
	moved, reason := moveProject(p, env)
	if moved == false {
		if err := s.SetActive(p.ID); err != nil {
			return projectFailure(err.Error())
		}
	}
	obj.Set("moved", moved)
	if reason != "" {
		obj.Set("not_moved_reason", reason)
	}
	if moved == "pending" {
		obj.Set("note", fmt.Sprintf("This chat moves to %s when this turn ends; commands in this turn still run in the current folder. If the folder is gone by then, the chat stays put.", p.PrimaryPath()))
	}
	return skills.PyJSONCompact(obj, true)
}
