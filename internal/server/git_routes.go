package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/worktree"
)

type gitRequest struct {
	Path, File, Message, Branch, Name, Base, ExistingBranch, WorktreePath string
	Push, Force                                                           bool
	Branches                                                              []string
	Numbers                                                               []int
}

var gitMutation sync.Mutex

type gitHubProbe struct {
	mu       sync.Mutex
	checked  time.Time
	response map[string]bool
}

func (p *gitHubProbe) result(refresh bool) map[string]bool {
	asked := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.response == nil || refresh && asked.After(p.checked) || time.Since(p.checked) >= 5*time.Minute {
		p.response = worktree.ProbeGH()
		p.checked = time.Now()
	}
	return p.response
}

func (s *Server) registerGit(mux *http.ServeMux) {
	for _, op := range []string{"branch/switch", "review/stage", "review/unstage", "review/revert", "review/commit", "review/push", "review/pr-list", "review/create-pr", "worktree/add", "worktree/remove"} {
		mux.HandleFunc("POST /api/git/"+op, s.handleGit)
	}
	for _, op := range []string{"status", "branches", "base-branches", "worktrees", "review/list", "review/diff", "file-diff", "review/rev-parse", "review/commit-context", "review/ship-info", "gh-auth"} {
		mux.HandleFunc("GET /api/git/"+op, s.handleGit)
	}
}

func (s *Server) handleGit(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	if s.authRequired || s.host != "" && !IsLoopbackHost(s.host) {
		writeFileProblem(w, 403, "Git access requires a loopback dashboard")
		return
	}
	q := r.URL.Query()
	profile, code, problem := resolveDashboardProfile(q.Get("profile"), true)
	if code != 0 {
		writeJSON(w, code, problem)
		return
	}
	ws := newLocalWorkspace(profile.Home)
	raw := q.Get("path")
	op := strings.TrimPrefix(r.URL.Path, "/api/git/")
	if op == "gh-auth" {
		refresh, _ := strconv.ParseBool(q.Get("refresh"))
		writeJSON(w, 200, s.gitHub.result(refresh))
		return
	}
	var body gitRequest
	writing := r.Method == "POST" && op != "review/pr-list"
	if r.Method == "POST" {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		d.DisallowUnknownFields()
		if d.Decode(&body) != nil || d.Decode(new(any)) != io.EOF || body.Path == "" {
			writeFileProblem(w, 422, "Invalid request body")
			return
		}
		raw = body.Path
	}
	if raw == "" {
		writeFileProblem(w, 422, "Path is required")
		return
	}
	locked := ws.lockedRoot
	cwd, _, e := ws.resolve(raw, writing)
	if e == errWorkspaceAccess {
		writeFileProblem(w, 403, e.Error())
		return
	}
	if e != nil {
		writeFileProblem(w, 400, e.Error())
		return
	}
	if locked != "" && !previewPathAllowed(locked, cwd) {
		writeFileProblem(w, 403, "Path outside managed files root")
		return
	}
	if st, e := os.Stat(cwd); e != nil || !st.IsDir() {
		writeFileProblem(w, 400, "Expected an existing directory")
		return
	}
	if writing {
		gitMutation.Lock()
		defer gitMutation.Unlock()
	}
	wd, _ := os.Getwd()
	v, e := worktree.OpenReview(cwd, profile.Home, func(path string) bool {
		if locked != "" && !previewPathAllowed(locked, path) {
			return false
		}
		if writing && (!managedWritable(path) || !previewPathAllowed(ws.home, path) && !previewPathAllowed(wd, path) && !(ws.dir != os.Getenv("HOME") && previewPathAllowed(ws.dir, path))) {
			return false
		}
		if !ws.allows(path) {
			return false
		}
		resolved, _, err := ws.resolve(path, false)
		return err == nil && resolved == path
	})
	if e != nil {
		writeFileProblem(w, 400, e.Error())
		return
	}
	var result any
	switch op {
	case "review/ship-info":
		result = v.ShipInfo()
	case "review/pr-list":
		result = v.PRList(body.Branches, body.Numbers)
	case "review/create-pr":
		result, e = v.CreatePR()
	case "worktree/add":
		result, e = v.AddTree(body.Name, body.Branch, body.Base, body.ExistingBranch)
	case "worktree/remove":
		result, e = v.RemoveTree(body.WorktreePath, body.Force)
	case "branch/switch":
		result, e = v.Switch(body.Branch)
	case "review/stage", "review/unstage", "review/revert":
		e = v.EditIndex(strings.TrimPrefix(op, "review/"), body.File)
		result = map[string]bool{"ok": true}
	case "review/commit":
		e = v.Commit(body.Message, body.Push)
		result = map[string]bool{"ok": true}
	case "review/push":
		e = v.Push()
		result = map[string]bool{"ok": true}
	case "status":
		result = v.Status()
	case "branches", "base-branches":
		result = map[string]any{"branches": v.Branches(op == "base-branches")}
	case "worktrees":
		result = map[string]any{"worktrees": v.Worktrees()}
	case "review/list":
		result = v.List(q.Get("scope"), q.Get("base"))
	case "review/diff", "file-diff":
		staged, _ := strconv.ParseBool(q.Get("staged"))
		diff, err := v.Diff(q.Get("file"), q.Get("scope"), q.Get("base"), staged, op == "file-diff")
		if err != nil {
			writeFileProblem(w, 400, err.Error())
			return
		}
		result = map[string]string{"diff": diff}
	case "review/rev-parse":
		result = map[string]any{"sha": v.RevParse(q.Get("ref"))}
	case "review/commit-context":
		result = v.CommitContext()
	default:
		http.NotFound(w, r)
		return
	}
	if e != nil {
		writeFileProblem(w, 400, e.Error())
		return
	}
	writeJSON(w, 200, result)
}
