package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
)

type CronFireForward func(home, job, token, fireAt string) (int, map[string]any)

func (s *Server) handleCronFire(w http.ResponseWriter, r *http.Request) {
	auth, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	token := strings.TrimSpace(auth)
	if !ok || !cron.VerifyFireToken(r.Context(), servingScope().Home, token) {
		writeJSON(w, 401, map[string]any{"error": "invalid fire token"})
		return
	}
	var req struct {
		ID     string `json:"job_id"`
		FireAt any    `json:"fire_at"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req) != nil || req.ID == "" {
		writeJSON(w, 400, map[string]any{"error": "missing job_id"})
		return
	}
	scopes, _, _ := dashboardTargets("all")
	for _, scope := range scopes {
		c, e := openDashboardCron(scope)
		if e != nil {
			continue
		}
		if _, e = os.Stat(c.store.JobsPath()); e != nil {
			continue
		}
		if _, e = c.store.Get(req.ID); e != nil {
			continue
		}
		stamp, _ := req.FireAt.(string)
		if s.forwardCronFire != nil {
			status, body := s.forwardCronFire(scope.Home, req.ID, token, stamp)
			if status >= 200 && status < 600 && body != nil {
				if _, ok := body["job_id"]; !ok {
					body["job_id"] = req.ID
				}
				if status == 503 {
					w.Header().Set("Retry-After", "60")
				}
				writeJSON(w, status, body)
				return
			}
		}
		// Persist the failure without including the bearer or a proxy response.
		_ = c.store.RewriteJobsRaw(func(jobs []map[string]any) ([]map[string]any, error) {
			for _, j := range jobs {
				if j["id"] == req.ID {
					j["last_fire_error"] = map[string]any{"at": time.Now().Format(time.RFC3339Nano), "detail": "scheduled fire could not be handed to the gateway (its control socket did not answer); the gateway process may be down, restarting or still starting"}
					break
				}
			}
			return jobs, nil
		})
		path := filepath.Join(scope.Home, "gateway_state.json")
		if dashboardFileAllowed(path) {
			data, _ := os.ReadFile(path)
			var state map[string]any
			if json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &state) == nil && state["desired_state"] == "stopped" {
				writeJSON(w, 200, map[string]any{"status": "gateway_stopped", "detail": "gateway deliberately stopped; fire dropped, jobs re-arm on next gateway start", "job_id": req.ID, "profile": scope.Name})
				return
			}
		}
		w.Header().Set("Retry-After", "60")
		writeJSON(w, 503, map[string]any{"error": "gateway unreachable; retry", "job_id": req.ID, "profile": scope.Name})
		return
	}
	writeJSON(w, 200, map[string]any{"status": "gone", "job_id": req.ID})
}
