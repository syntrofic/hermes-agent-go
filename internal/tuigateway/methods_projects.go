package tuigateway

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/projects"
)

func init() {
	for _, op := range []string{"list", "get", "create", "update", "add_folder", "remove_folder", "set_primary", "set_active", "archive", "delete", "for_cwd"} {
		Register("projects."+op, projectHandler(op))
	}
}

// Resolve explicitly on each request. Concurrent RPCs must never switch
// process-wide HERMES_HOME or fall back to the launch profile after a miss.
func projectHome(profile string) (string, bool) {
	launch := home.Dir()
	if profile == "" {
		return launch, true
	}
	root := home.RootForEnvHome(launch, launch)
	name := strings.ToLower(profile)
	if name == "hermes" || name == ".hermes" {
		if st, err := os.Stat(filepath.Join(root, "profiles", name)); err != nil || !st.IsDir() {
			name = "default"
		}
	}
	if name == "default" {
		return root, true
	}
	if !home.ProfileIDRe.MatchString(name) {
		return "", false
	}
	dir := filepath.Join(root, "profiles", name)
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return "", false
	}
	return dir, true
}

var errMissingProject = errors.New("no such project")

func projectHandler(op string) Handler {
	return func(c Conn, rid any, params map[string]any) any {
		profile := StrParam(params, "profile", "")
		dir, ok := projectHome(profile)
		if !ok {
			return Err(rid, 4064, "Profile '"+profile+"' does not exist.")
		}
		db, err := projects.Open(dir)
		if err != nil {
			return Err(rid, 5061, err.Error())
		}
		defer db.Close()
		result, err := projectRequest(dir, db, op, params)
		if err == nil {
			return OK(rid, result)
		}
		var arg projects.ArgumentError
		switch {
		case errors.Is(err, errMissingProject):
			return Err(rid, 5062, err.Error())
		case errors.As(err, &arg):
			return Err(rid, 5063, err.Error())
		default:
			return Err(rid, 5061, err.Error())
		}
	}
}

func projectList(db *projects.Store) (map[string]any, error) {
	ps, err := db.List(true)
	if err != nil {
		return nil, err
	}
	id, err := db.ActiveID()
	if err != nil {
		return nil, err
	}
	return map[string]any{"projects": ps, "active_id": projectActive(id)}, nil
}

func projectActive(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func projectRequest(dir string, db *projects.Store, op string, params map[string]any) (map[string]any, error) {
	str := func(key string) string { return strOrEmpty(params[key]) }
	opt := func(key string) *string {
		if params[key] == nil {
			return nil
		}
		v := str(key)
		return &v
	}
	byID := func(id string) (map[string]any, error) {
		p, err := db.Get(id)
		return map[string]any{"project": p}, err
	}
	id := str("id")
	switch op {
	case "tree", "project_sessions":
		return projectTreeRequest(dir, db, op, params)
	case "discover_repos", "record_repos":
		return repoRequest(dir, db, op, params)
	case "list":
		return projectList(db)
	case "create":
		folders := []string{}
		switch raw := params["folders"].(type) {
		case []any:
			for _, v := range raw {
				folders = append(folders, strOrEmpty(v))
			}
		case []string:
			folders = raw
		}
		pid, err := db.Create(projects.CreateOptions{
			Name: str("name"), Folders: folders, Slug: str("slug"), Primary: str("primary_path"),
			Description: opt("description"), Icon: opt("icon"), Color: opt("color"), Board: str("board_slug"),
		})
		if err != nil {
			return nil, err
		}
		if PyTruthy(params["use"]) {
			if err = db.SetActive(pid); err != nil {
				return nil, err
			}
		}
		return byID(pid)
	case "for_cwd":
		cwd := completionCWD(map[string]any{"cwd": strings.TrimSpace(str("cwd"))})
		p, err := db.ForPath(cwd, false)
		if err != nil {
			return nil, err
		}
		return map[string]any{"project": p, "cwd": cwd, "branch": gitprobe.Branch(cwd)}, nil
	case "set_active":
		if id == "" {
			return map[string]any{"active_id": nil}, db.SetActive("")
		}
	}
	p, err := db.Get(id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, errMissingProject
	}
	switch op {
	case "get":
		return map[string]any{"project": p}, nil
	case "set_active":
		return map[string]any{"active_id": p.ID}, db.SetActive(p.ID)
	case "archive", "delete":
		if op == "archive" {
			_, err = db.Archive(p.ID, !PyTruthy(params["restore"]))
		} else {
			_, err = db.Delete(p.ID)
		}
		if err != nil {
			return nil, err
		}
		return projectList(db)
	case "update":
		_, err = db.Update(p.ID, projects.UpdateOptions{Name: opt("name"), Description: opt("description"), Icon: opt("icon"), Color: opt("color"), Board: opt("board_slug")})
	case "add_folder":
		_, err = db.AddFolder(p.ID, str("path"), opt("label"), PyTruthy(params["is_primary"]))
	case "remove_folder":
		_, err = db.RemoveFolder(p.ID, str("path"))
	case "set_primary":
		_, err = db.SetPrimary(p.ID, str("path"))
	}
	if err != nil {
		return nil, err
	}
	return byID(p.ID)
}
