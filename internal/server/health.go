// Package server holds the P10 dashboard/serve HTTP surface.
// P10a only implements the official unauthenticated /api/health typography;
// the CLI does not start a listener (see DECISIONS.md).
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
func NewHealth() Health {
	commit := version.Commit
	if commit == "" {
		commit = "dev"
	}
	return Health{
		OK:             true,
		Version:        version.Version,
		DisplayVersion: version.Version,
		Commit:         commit,
		AuthRequired:   false,
	}
}

// HealthHandler serves official GET /api/health. It does not require a token.
func HealthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(NewHealth())
}

// Handler is the P10a HTTP surface (health only).
func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", HealthHandler)
	return mux
}
