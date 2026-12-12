package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/kanbantransfer"
	"github.com/syntrofic/hermes-agent-go/internal/projects"
)

var kbBoardWrites sync.Mutex

func (k *kanbanRequest) projects() {
	all, err := projects.DashboardList(home.Dir())
	if err != nil {
		k.fail(500, "failed to list projects: "+err.Error())
		return
	}
	nonnil := func(s *string) string {
		if s != nil {
			return *s
		}
		return ""
	}
	rows := []kbRow{}
	for _, p := range all {
		rows = append(rows, kbRow{"id": p.ID, "slug": p.Slug, "name": p.Name, "primary_path": nonnil(p.Primary), "icon": nonnil(p.Icon), "color": nonnil(p.Color)})
	}
	k.send(kbRow{"projects": rows})
}
func kbAnnotate(board kanban.Board, known []projects.Project, stats bool) kbRow {
	var projectName any
	for _, p := range known {
		if board.ProjectID == p.ID {
			projectName = p.Name
			break
		}
	}
	kind := "scratch"
	if dir, ok := board.DefaultWorkdir.(string); ok && strings.TrimSpace(dir) != "" {
		kind = "dir"
		if gitprobe.Resolve(dir).Repo != "" {
			kind = "worktree"
		}
	}
	row := kbRow{"slug": board.Slug, "name": board.Name, "description": board.Description, "icon": board.Icon, "color": board.Color, "default_workdir": board.DefaultWorkdir, "project_id": board.ProjectID, "project_name": projectName, "archived": board.Archived, "created_at": board.CreatedAt, "default_workspace_kind": kind}
	if stats {
		row["db_path"] = board.DBPath
		row["is_current"] = board.IsCurrent
		row["counts"] = board.Counts
		total := 0
		for name, n := range board.Counts {
			if name != "archived" {
				total += n
			}
		}
		row["total"] = total
	}
	return row
}

func (k *kanbanRequest) boards() {
	known, _ := projects.DashboardProjects(home.Dir(), true)
	rows := []kbRow{}
	for _, board := range kanban.ListBoards(kanban.ListOpts{All: parseOfficialBool(k.r.URL.Query().Get("include_archived"))}) {
		rows = append(rows, kbAnnotate(board, known, true))
	}
	k.send(kbRow{"boards": rows, "current": kanban.CurrentBoard()})
}

func kbExpandPath(raw string) string {
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		if root, err := os.UserHomeDir(); err == nil {
			return root + raw[1:]
		}
	}
	return raw
}
func kbSafeBoardRoot() bool {
	return kbPathSafe(filepath.Join(kanban.Home(), "kanban"), kanban.BoardsRoot(), kanban.CurrentBoardPath(), filepath.Join(kanban.BoardsRoot(), "_archived"))
}
func (k *kanbanRequest) boardWrite() {
	var body struct {
		Slug, Name, Description, Icon, Color *string
		Workdir                              *string `json:"default_workdir"`
		ProjectID                            *string `json:"project_id"`
		Switch                               bool
	}
	if !k.decode(&body) {
		return
	}
	create := k.r.Method == "POST"
	kbBoardWrites.Lock()
	defer kbBoardWrites.Unlock()
	slug := k.r.PathValue("slug")
	if create {
		if body.Slug == nil {
			k.fail(422, "slug is required")
			return
		}
		slug = *body.Slug
	}
	slug, err := kanban.RequireSlug(slug)
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	if !kbSafeBoardRoot() || !kbPathSafe(kanban.BoardDir(slug), kanban.MetadataPath(slug), kanban.DBPath(slug)) {
		k.fail(400, "board path is unavailable")
		return
	}
	if !create && !kanban.BoardExists(slug) {
		k.fail(404, "board '"+slug+"' does not exist")
		return
	}
	if body.Workdir != nil {
		dir := kbExpandPath(strings.TrimSpace(*body.Workdir))
		if dir != "" {
			if !filepath.IsAbs(dir) {
				k.fail(400, "Project directory must be an absolute path.")
				return
			}
			if info, e := os.Stat(dir); e != nil || !info.IsDir() {
				k.fail(400, "Project directory must be an existing directory.")
				return
			}
			dir, err = filepath.EvalSymlinks(dir)
			if err != nil {
				k.fail(400, err.Error())
				return
			}
		}
		body.Workdir = &dir
		if create && dir == "" {
			body.Workdir = nil
		}
	}
	known, err := projects.DashboardProjects(home.Dir(), true)
	if body.ProjectID != nil {
		ref := strings.TrimSpace(*body.ProjectID)
		if ref == "" {
			if create {
				body.ProjectID = nil
			} else {
				body.ProjectID = &ref
			}
		} else {
			if err != nil {
				k.fail(500, "projects unavailable: "+err.Error())
				return
			}
			var found bool
			for _, p := range known {
				if p.ID != ref && p.Slug != ref {
					continue
				}
				body.ProjectID = &p.ID
				found = true
				if body.Workdir == nil && p.Primary != nil && *p.Primary != "" {
					body.Workdir = p.Primary
				}
				break
			}
			if !found {
				k.fail(400, fmt.Sprintf("project '%s' does not exist", ref))
				return
			}
		}
	}
	patch := kanban.MetaPatch{Name: body.Name, Description: body.Description, Icon: body.Icon, Color: body.Color, DefaultWorkdir: body.Workdir, ProjectID: body.ProjectID}
	var meta kanban.Board
	if create {
		meta, err = kanban.CreateBoard(slug, patch)
	} else {
		meta, err = kanban.WriteBoardMetadata(slug, patch)
	}
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	data := kbRow{"board": kbAnnotate(meta, known, false)}
	if create {
		if body.Switch {
			if _, err = kanban.SetCurrentBoard(slug); err != nil {
				k.fail(400, err.Error())
				return
			}
		}
		data["current"] = kanban.CurrentBoard()
	}
	k.send(data)
}
func (k *kanbanRequest) boardDelete() {
	kbBoardWrites.Lock()
	defer kbBoardWrites.Unlock()
	slug, err := kanban.RequireSlug(k.r.PathValue("slug"))
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	if !kbSafeBoardRoot() || !kbPathSafe(kanban.BoardDir(slug), kanban.MetadataPath(slug)) {
		k.fail(400, "board path is unavailable")
		return
	}
	if !kanban.BoardExists(slug) {
		k.fail(400, "board '"+slug+"' does not exist")
		return
	}
	result, err := kanban.RemoveBoard(slug, !parseOfficialBool(k.r.URL.Query().Get("delete")))
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	k.send(kbRow{"result": kbRow{"slug": result.Slug, "action": result.Action, "new_path": result.NewPath}, "current": kanban.CurrentBoard()})
}
func (k *kanbanRequest) boardSwitch() {
	kbBoardWrites.Lock()
	defer kbBoardWrites.Unlock()
	slug, status, msg := kbBoardSlug(k.r.PathValue("slug"), true)
	if status != 0 {
		k.fail(status, msg)
		return
	}
	if !kbSafeBoardRoot() {
		k.fail(400, "board path is unavailable")
		return
	}
	if _, err := kanban.SetCurrentBoard(slug); err != nil {
		k.fail(400, err.Error())
		return
	}
	k.send(kbRow{"current": slug})
}
func (k *kanbanRequest) boardExport() {
	body := struct {
		Output            string
		Attachments, Logs bool
	}{Attachments: true}
	if !k.decode(&body) {
		return
	}
	kbBoardWrites.Lock()
	defer kbBoardWrites.Unlock()
	slug, code, msg := kbBoardSlug(k.r.PathValue("slug"), true)
	if code != 0 {
		k.fail(code, msg)
		return
	}
	output := strings.TrimSpace(body.Output)
	if output == "" {
		staging := filepath.Join(kanban.Home(), "kanban", "board-exports")
		if !kbPathSafe(staging) {
			k.fail(400, "export directory is unavailable")
			return
		}
		output = filepath.Join(staging, slug+"-"+time.Now().Format("20060102-150405")+".tar.gz")
	}
	result, err := kanbantransfer.Export(slug, output, body.Attachments, body.Logs)
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	k.send(result)
}
func (k *kanbanRequest) boardImport() {
	var body struct {
		Archive, Slug string
		Switch        bool
	}
	if !k.decode(&body) {
		return
	}
	archive := kbExpandPath(strings.TrimSpace(body.Archive))
	if archive == "" {
		k.fail(400, "archive path is required")
		return
	}
	if info, err := os.Lstat(archive); err != nil || !info.Mode().IsRegular() {
		k.fail(404, "archive not found: "+archive)
		return
	}
	kbBoardWrites.Lock()
	defer kbBoardWrites.Unlock()
	if !kbSafeBoardRoot() {
		k.fail(400, "board path is unavailable")
		return
	}
	result, err := kanbantransfer.Import(archive, strings.TrimSpace(body.Slug), body.Switch)
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	k.send(struct {
		kanbantransfer.ImportResult
		Current string `json:"current"`
	}{result, kanban.CurrentBoard()})
}
