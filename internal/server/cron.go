package server

import (
	"errors"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type dashboardCron struct {
	scope dashboardScope
	store *cron.Store
}

func openDashboardCron(scope dashboardScope) (*dashboardCron, error) {
	store := cron.NewStore(scope.Home)
	store.Location = time.Local
	for _, path := range []string{scope.Home, store.Dir(), filepath.Join(store.Dir(), "output")} {
		if st, e := os.Lstat(path); e == nil && !st.IsDir() || e != nil && !os.IsNotExist(e) {
			return nil, errors.New("Invalid cron directory")
		}
	}
	files := []string{store.JobsPath(), store.JobsLockPath()}
	for _, name := range []string{"executions.db", "executions.db-wal", "executions.db-shm", "executions.db-journal"} {
		files = append(files, filepath.Join(store.Dir(), name))
	}
	for _, path := range files {
		if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() || e != nil && !os.IsNotExist(e) {
			return nil, errors.New("Invalid cron store")
		}
	}
	return &dashboardCron{scope, store}, nil
}

func (c *dashboardCron) annotate(job map[string]any) map[string]any {
	job["profile"], job["profile_name"] = c.scope.Name, c.scope.Name
	job["is_default_profile"] = c.scope.Name == "default"
	job["hermes_home"] = c.scope.Home
	job["scheduler_heartbeat_age_s"] = nil
	if age := c.store.TickerHealth().Heartbeat; age >= 0 {
		job["scheduler_heartbeat_age_s"] = age
	}
	return job
}

func (c *dashboardCron) send(w http.ResponseWriter, job cron.Job, err error) {
	if err != nil {
		dashboardFailure(w, 400, err.Error())
		return
	}
	data, e := job.Record()
	if e != nil {
		dashboardFailure(w, 500, "Invalid cron record")
		return
	}
	writeJSON(w, 200, c.annotate(data))
}

func (s *Server) listDashboardCron(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("profile"))
	all := name == "" || strings.EqualFold(name, "all")
	if all {
		name = "all"
	}
	scopes, code, p := dashboardTargets(name)
	if code != 0 {
		writeJSON(w, code, p)
		return
	}
	rows := []map[string]any{}
	seen := map[string]bool{}
	for _, scope := range scopes {
		c, e := openDashboardCron(scope)
		var jobs []map[string]any
		if e == nil {
			if _, e = os.Stat(c.store.JobsPath()); os.IsNotExist(e) {
				continue
			}
			jobs, e = c.store.LoadJobsRaw()
		}
		if e != nil {
			if all {
				continue
			}
			dashboardFailure(w, 500, "Cannot read cron store")
			return
		}
		for _, job := range jobs {
			id := kbText(job["id"])
			if id != "" && id != "unknown" && all {
				if seen[id] {
					continue
				}
				seen[id] = true
			}
			rows = append(rows, c.annotate(job))
		}
	}
	writeJSON(w, 200, rows)
}

func (s *Server) createDashboardCron(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	var form cronCreateForm
	if !dashboardJSON(w, r, &form) {
		return
	}
	if form.Schedule == nil {
		dashboardFailure(w, 422, "schedule is required")
		return
	}
	scope, code, p := resolveSessionProfile(r)
	if code != 0 {
		writeJSON(w, code, p)
		return
	}
	c, e := openDashboardCron(scope)
	if e != nil {
		dashboardFailure(w, 400, e.Error())
		return
	}
	job, e := c.create(form)
	c.send(w, job, e)
}

// A desktop's active profile is a hint. Prefer a matching named copy, then
// search the default and other profiles using the same order as the list.
func lookupDashboardCron(w http.ResponseWriter, r *http.Request) (*dashboardCron, cron.Job) {
	ref := r.PathValue("job_id")
	var none cron.Job
	scopes, _, _ := dashboardTargets("all")
	if name := r.URL.Query().Get("profile"); name != "" && name != "all" {
		hint, code, p := resolveSessionProfile(r)
		if code != 0 {
			writeJSON(w, code, p)
			return nil, none
		}
		scopes = append([]dashboardScope{hint}, slices.DeleteFunc(scopes, func(x dashboardScope) bool { return x.Home == hint.Home })...)
	}
	for _, scope := range scopes {
		c, e := openDashboardCron(scope)
		if e != nil {
			continue
		}
		if _, e = os.Stat(c.store.JobsPath()); e != nil {
			continue
		}
		job, e := c.store.Resolve(ref)
		if e == nil && (job.ID == ref || job.Name == ref) {
			return c, job
		}
	}
	dashboardFailure(w, 404, "Job not found")
	return nil, none
}

func (s *Server) dashboardCronAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.requireToken(w, r) {
			return
		}
		c, job := lookupDashboardCron(w, r)
		if c == nil {
			return
		}
		id := job.ID
		var err error
		switch action {
		case "update":
			var body struct {
				Updates map[string]any `json:"updates"`
			}
			if !dashboardJSON(w, r, &body) {
				return
			}
			if body.Updates == nil {
				dashboardFailure(w, 422, "updates is required")
				return
			}
			data, e := c.edit(id, body.Updates)
			if e != nil {
				dashboardFailure(w, 400, e.Error())
				return
			}
			writeJSON(w, 200, c.annotate(data))
			return
		case "delete":
			if _, e := c.store.Remove(id); e != nil {
				dashboardFailure(w, 400, e.Error())
				return
			}
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		case "pause":
			job, err = c.store.Pause(id)
		case "resume":
			job, err = c.store.Resume(id)
		case "cancel":
			result, e := c.store.CancelRun(id, "cancelled on request (Stop)")
			if e != nil {
				dashboardFailure(w, 400, e.Error())
				return
			}
			data := map[string]any{"success": true, "cancelled": false, "execution_id": nil, "detail": "No run of this job is in flight — nothing to cancel."}
			if result != nil {
				data = map[string]any{"success": true, "cancelled": true, "execution_id": result.ExecutionID, "status": result.Status, "pid": result.PID, "detail": "Cancel requested; the run stops at its next cancel check."}
			}
			data["job_id"] = id
			writeJSON(w, 200, c.annotate(data))
			return
		case "trigger":
			var runner cron.Runner
			if c.scope.Home != servingScope().Home {
				runner = cron.ProfileRunner{Home: c.scope.Home}
			}
			result, e := c.store.Trigger(r.Context(), id, runner)
			if e != nil {
				dashboardFailure(w, 400, e.Error())
				return
			}
			if result.Skipped != "" {
				dashboardFailure(w, 409, "Job is already running or was claimed by another scheduler")
				return
			}
			job = result.Job
		}
		c.send(w, job, err)
	}
}

func (s *Server) registerCron(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cron/blueprints", s.dashboardCronCatalog)
	mux.HandleFunc("GET /api/cron/delivery-targets", s.dashboardCronCatalog)
	mux.HandleFunc("POST /api/cron/blueprints/instantiate", s.dashboardCronCatalog)
	mux.HandleFunc("GET /api/cron/jobs", s.listDashboardCron)
	mux.HandleFunc("POST /api/cron/jobs", s.createDashboardCron)
	const job = "/api/cron/jobs/{job_id}"
	mux.HandleFunc("GET "+job+"/runs", s.dashboardCronRuns)
	mux.HandleFunc("GET "+job, s.dashboardCronAction("get"))
	mux.HandleFunc("PUT "+job, s.dashboardCronAction("update"))
	mux.HandleFunc("DELETE "+job, s.dashboardCronAction("delete"))
	for _, op := range []string{"pause", "resume", "cancel", "trigger"} {
		mux.HandleFunc("POST "+job+"/"+op, s.dashboardCronAction(op))
	}
}
