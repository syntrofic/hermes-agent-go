// Package server holds the P10 dashboard/serve HTTP surface.
package server

import (
	"encoding/json"
	"net/http"

	"github.com/syntrofic/hermes-agent-go/internal/version"
)

// Health is official GET /api/health JSON from hermes_cli.web_routers.status.get_health.
type Health struct {
	OK             bool   `json:"ok"`
	Version        string `json:"version"`
	DisplayVersion string `json:"displayVersion"`
	Commit         string `json:"commit"`
	AuthRequired   bool   `json:"auth_required"`
}

// NewHealth returns official /api/health typography for this process.
// version and displayVersion are this port's targeted official release
// (0.23.6). commit is this binary's build commit (ldflags), not the
// official hermes-agent SHA, so a desktop client will not treat this
// backend as the official checkout.
func NewHealth(authRequired bool) Health {
	commit := version.Commit
	if commit == "" {
		commit = "dev"
	}
	return Health{
		OK:             true,
		Version:        version.Version,
		DisplayVersion: version.Version,
		Commit:         commit,
		AuthRequired:   authRequired,
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, NewHealth(s.authRequired))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
