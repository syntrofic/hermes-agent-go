package server

import (
	"net/http"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

// Identity is official GET /api/host/identity (token-gated).
type Identity struct {
	OK              bool   `json:"ok"`
	ProtocolVersion int    `json:"protocolVersion"`
	PID             int    `json:"pid"`
	Role            string `json:"role"`
	ServesSpa       bool   `json:"servesSpa"`
}

// IdleProof is official GET /api/health/idle after `{ok: true, **idle_proof()}`.
type IdleProof struct {
	OK     bool `json:"ok"`
	Idle   any  `json:"idle"`
	Reason any  `json:"reason"`
	Detail any  `json:"detail,omitempty"`
}

func (s *Server) handleIdentity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireToken(w, r) {
		return
	}
	role := s.role
	if role == "" {
		role = "serve"
	}
	writeJSON(w, http.StatusOK, Identity{
		OK:              true,
		ProtocolVersion: 1,
		PID:             os.Getpid(),
		Role:            role,
		ServesSpa:       s.servesSpa,
	})
}

func (s *Server) handleIdle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireToken(w, r) {
		return
	}
	// P10b serve does not run agent turns, cron, or human-input ledgers.
	// Official idle_proof is True only when no turn is in flight and nothing
	// waits on a human; that is true of this health-only process. This is
	// not a retirement permit (POST /api/health/retirement stays unimplemented).
	writeJSON(w, http.StatusOK, IdleProof{OK: true, Idle: true, Reason: nil})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, s.statusPayload(s.hasValidSessionToken(r)))
}

func (s *Server) statusPayload(verified bool) map[string]any {
	_ = verified // unverified redaction applies to platform/exit prose we leave empty
	cfgPath := home.ConfigPath()
	current, latest, err := config.CheckVersions(cfgPath)
	if err != nil {
		// Official tolerant runtime status falls back rather than 500.
		current, latest = 0, config.LatestVersion()
	}
	snap := gateway.ProbeHome(home.Dir())
	gatewayRunning := snap.Running
	gatewayState := "stopped"
	if gatewayRunning {
		gatewayState = "running"
	}
	var gatewayPID any
	if gatewayRunning && len(snap.PIDs) > 0 {
		gatewayPID = snap.PIDs[0]
	}
	activeAgents := 0
	busy := false
	drainable := gatewayRunning && (gatewayState == "running" || gatewayState == "degraded")
	if drainable {
		busy = activeAgents > 0
	}

	profiles := make([]string, 0)
	for _, p := range gateway.ListProfiles() {
		profiles = append(profiles, p.Name)
	}
	parked := make([]string, 0)
	authProviders := []string{}
	authFlows := []string{}

	// Missing state.db is not corrupt; official /api/status must not create it.
	storageStatus := "ok"

	dashboard := map[string]any{
		"status":                  "ok",
		"recent_unhandled_errors": 0,
		"last_error_at":           nil,
		"selftest":                "unknown",
	}
	components := map[string]any{
		"gateway": map[string]any{
			"status": ifFalse(gatewayRunning && (gatewayState == "running" || gatewayState == "draining"), "degraded"),
			"state":  gatewayState,
		},
		"dashboard": dashboard,
		"storage":   map[string]any{"status": storageStatus},
		"platforms": map[string]any{"status": "ok", "configured": 0, "connected": 0},
	}
	overall := "ok"
	for _, item := range components {
		m, _ := item.(map[string]any)
		if m["status"] != "ok" {
			overall = "degraded"
		}
	}

	var healthURL any
	if v := strings.TrimSpace(os.Getenv("GATEWAY_HEALTH_URL")); v != "" {
		healthURL = v
	}

	status := map[string]any{
		"version":                     version.Version,
		"release_date":                version.ReleaseDate,
		"import_keep_host":            1,
		"config_version":              current,
		"latest_config_version":       latest,
		"can_update_hermes":           true,
		"gateway_running":             gatewayRunning,
		"gateway_state":               gatewayState,
		"gateway_platforms":           map[string]any{},
		"gateway_exit_reason":         nil,
		"gateway_updated_at":          nil,
		"gateway_heartbeat_stale_s":   nil,
		"gateway_shared_with":         nil,
		"active_agents":               activeAgents,
		"gateway_busy":                busy,
		"gateway_drainable":           drainable,
		"restart_drain_timeout":       0.0,
		"active_sessions":             0,
		"auth_required":               s.authRequired,
		"auth_providers":              authProviders,
		"auth_flows":                  authFlows,
		"peer_access":                 0,
		"nous_session_valid":          "unknown",
		"shared_profile_warning":      false,
		"components":                  components,
		"overall":                     overall,
		"profiles":                    profiles,
		"parked_profiles":             parked,
		"isolated_profile":            nil,
		"gateway_mode":                "none",
		"multiplex_standalone_reason": nil,
	}
	if !s.authRequired {
		status["hermes_home"] = home.Dir()
		status["config_path"] = cfgPath
		status["env_path"] = home.EnvPath()
		status["gateway_pid"] = gatewayPID
		status["gateway_health_url"] = healthURL
		status["gateways"] = []any{}
	}
	return status
}

func ifFalse(ok bool, degraded string) string {
	if ok {
		return "ok"
	}
	return degraded
}
