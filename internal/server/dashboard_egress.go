package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/egress"
)

func (s *Server) handleEgressStatus(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	scope, ok := dashboardRequestScope(w, r, nil)
	if !ok {
		return
	}
	dir := filepath.Join(scope.Home, "proxy")
	if st, err := os.Lstat(dir); err == nil && !st.IsDir() {
		configWriteFailure(w)
		return
	}
	for _, name := range []string{"config.yaml", ".env", "proxy/mappings.json", "proxy/proxy.yaml", "proxy/iron-proxy.pid", "proxy/ca.crt"} {
		if !dashboardFileAllowed(filepath.Join(scope.Home, name)) {
			configWriteFailure(w)
			return
		}
	}
	cfg, err := config.LoadUser(filepath.Join(scope.Home, "config.yaml"))
	if err != nil {
		configWriteFailure(w)
		return
	}
	enabled := cfgGet(cfg, "proxy", "enabled") == true
	enforce := cfgGet(cfg, "proxy", "enforce_on_docker") != false
	source, _ := cfgGet(cfg, "proxy", "credential_source").(string)
	if source == "" {
		source = "env"
	}
	st := egress.DashboardStatus(dir)
	yn := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	or := func(s, def string) string {
		if s == "" {
			return def
		}
		return s
	}
	process := "(stopped)"
	if st.PID != 0 {
		process = fmt.Sprintf("pid %d", st.PID)
	}
	lines := []string{"Egress proxy status", "",
		"Enabled: " + yn(enabled),
		"Binary: " + or(st.BinaryPath, "(missing)"),
		"Binary version: " + or(st.BinaryVersion, "(unknown)"),
		"Config: " + or(st.ConfigPath, "(not generated)"),
		"CA cert: " + or(st.CACertPath, "(not generated)"),
		fmt.Sprintf("Tunnel port: %d", st.TunnelPort),
		"Process: " + process,
		"Listening: " + yn(st.Listening),
		"Credential src: " + source,
		"Docker enforce: " + yn(enforce),
		"Scope: Docker backend only in this release",
	}
	if mappings := egress.LoadMappingsAt(dir); len(mappings) > 0 {
		lines = append(lines, "", "Token mappings:")
		for _, m := range mappings {
			lines = append(lines, fmt.Sprintf("  - %s: %s (%s)", m.RealEnvName, config.MaskSecret(m.ProxyToken), strings.Join(m.Hosts, ", ")))
		}
	}
	env := egress.Env(dotenv.ParseFile(filepath.Join(scope.Home, ".env")))
	if scope.Home == servingScope().Home {
		env = egress.ProcessEnv()
	}
	if uncovered := egress.DiscoverUncoveredProviders(nil, env); len(uncovered) > 0 {
		lines = append(lines, "", "Uncovered providers (real credentials still visible inside the sandbox):")
		for _, name := range uncovered {
			lines = append(lines, "  - "+name)
		}
	}
	if enabled && !st.Configured() {
		lines = append(lines, "", "Next: run `hermes egress setup` to mint tokens and write proxy.yaml.")
	} else if enabled && !(st.PID != 0 && st.Listening) {
		lines = append(lines, "", "Next: run `hermes egress start` before launching Docker sandboxes.")
	}
	writeJSON(w, 200, map[string]string{"text": strings.Join(lines, "\n")})
}
