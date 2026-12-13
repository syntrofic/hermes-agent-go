package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/console"
)

// LoopbackHosts is official _LOOPBACK_HOST_VALUES.
var LoopbackHosts = map[string]struct{}{
	"localhost": {},
	"127.0.0.1": {},
	"::1":       {},
}

// ErrNonLoopback is retained for older call sites; Listen no longer returns it.
// Non-loopback binds engage the auth gate (see ShouldRequireAuth).
var ErrNonLoopback = fmt.Errorf("non-loopback bind is not implemented")

// Options configure a hermes serve listener (default host 127.0.0.1).
type Options struct {
	ProfileActions         ProfileActions
	ForwardCronFire        CronFireForward
	GatewayPlan            func() map[string]any
	RunConsole             console.Runner
	ToolProbes             ToolProbes
	MutateSession          SessionMutation
	WebDir, InitialProfile string
	Host                   string
	Port                   int
	Token                  string
	Role                   string
	ServesSpa              bool
	Interrupt              <-chan struct{}
}

// Server is a hermes serve listener (loopback or gated non-loopback).
type Server struct {
	profiles        ProfileActions
	gitHub          gitHubProbe
	forwardCronFire CronFireForward
	downloads       downloadTickets
	signins         dashboardSignIns
	gatewayActions  gatewayActions
	runConsole      console.Runner
	toolProbes      ToolProbes
	mutateSession   SessionMutation
	webDir          string
	index           []byte
	authRequired    bool
	wsTickets       dashboardTickets
	revealWindow    dashboardRevealWindow
	token           string
	role            string
	servesSpa       bool
	host            string
	ln              net.Listener
	http            *http.Server
	interrupt       <-chan struct{}
	errc            chan error
	serveCtx        context.Context
	serveCancel     context.CancelFunc
}

// IsLoopbackHost reports official loopback bind names (localhost, 127.0.0.1, ::1).
func IsLoopbackHost(host string) bool {
	h := strings.TrimSpace(host)
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	_, ok := LoopbackHosts[h]
	return ok
}

// Listen binds host:port. Default host is 127.0.0.1. Non-loopback hosts engage
// the auth gate and refuse to start when no auth provider is registered
// (official June 2026 hardening). Tests should only bind loopback addresses.
// Port 0 asks the OS for a free port. The caller must Close the server.
func Listen(opts Options) (*Server, error) {
	host := strings.TrimSpace(opts.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	needAuth := ShouldRequireAuth(host)
	if needAuth && len(authProviders()) == 0 {
		return nil, &ErrAuthRequired{Host: host, Message: NoAuthProviderMessage(host)}
	}
	token := opts.Token
	if token == "" {
		var err error
		token, err = ResolveSessionToken()
		if err != nil {
			return nil, err
		}
		if token == "" {
			return nil, fmt.Errorf("failed to mint a dashboard session token")
		}
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprintf("%d", opts.Port)))
	if err != nil {
		return nil, err
	}
	serveCtx, serveCancel := context.WithCancel(context.Background())
	s := &Server{
		gatewayActions:  gatewayActions{plan: opts.GatewayPlan},
		runConsole:      opts.RunConsole,
		toolProbes:      opts.ToolProbes,
		forwardCronFire: opts.ForwardCronFire,
		profiles:        opts.ProfileActions,
		authRequired:    needAuth,
		mutateSession:   opts.MutateSession,
		token:           token,
		role:            opts.Role,
		servesSpa:       opts.ServesSpa,
		host:            host,
		ln:              ln,
		interrupt:       opts.Interrupt,
		errc:            make(chan error, 1),
		serveCtx:        serveCtx,
		serveCancel:     serveCancel,
	}
	if opts.ServesSpa {
		if err := s.prepareDashboard(opts.WebDir, opts.InitialProfile); err != nil {
			serveCancel()
			ln.Close()
			return nil, err
		}
	}
	if s.role == "" {
		s.role = "serve"
	}
	s.http = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(_ net.Listener) context.Context {
			return serveCtx
		},
	}
	go func() {
		err := s.http.Serve(ln)
		if err == http.ErrServerClosed {
			err = nil
		}
		s.errc <- err
	}()
	return s, nil
}

// Handler is the loopback HTTP surface: public /api/health, /api/status,
// /api/config/defaults, and /api/config/schema; token-gated /api/host/identity,
// /api/health/idle, /api/ws, GET /api/sessions, GET /api/sessions/search,
// GET /api/sessions/stats, GET /api/sessions/{id}, GET /api/sessions/{id}/messages,
// GET /api/sessions/{id}/timeline, and GET /api/config.
func (s *Server) Handler() http.Handler {
	if s == nil {
		s = &Server{authRequired: false}
	}
	mux := http.NewServeMux()
	s.registerGatewayActions(mux)
	s.registerTools(mux)
	s.registerMCP(mux)
	s.registerSkills(mux)
	s.registerFS(mux)
	s.registerGit(mux)
	s.registerManaged(mux)
	s.registerMedia(mux)
	s.registerCustomEndpoints(mux)
	s.registerPoolRoutes(mux)
	s.registerOAuthProviders(mux)
	s.registerModelRoutes(mux)
	s.registerMemoryRoutes(mux)
	mux.HandleFunc("GET /api/egress/status", s.handleEgressStatus)
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/learning/graph", s.handleLearning)
	mux.HandleFunc("/api/learning/node", s.handleLearning)
	mux.HandleFunc("/api/ui-preferences", s.handlePreferences)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/config/defaults", s.handleConfigDefaults)
	mux.HandleFunc("/api/config/schema", s.handleConfigSchema)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/config/raw", s.handleConfigRaw)
	mux.HandleFunc("GET /api/auth/me", s.handleAuthMe)
	mux.HandleFunc("GET /api/auth/providers", s.handleAuthProviders)
	mux.HandleFunc("POST /api/auth/ws-ticket", s.handleAuthTicket)
	mux.HandleFunc("GET /api/env", s.handleDashboardEnv)
	mux.HandleFunc("PUT /api/env", s.handleDashboardEnv)
	mux.HandleFunc("DELETE /api/env", s.handleDashboardEnv)
	mux.HandleFunc("POST /api/env/reveal", s.handleDashboardEnv)
	mux.HandleFunc("/api/host/identity", s.handleIdentity)
	mux.HandleFunc("/api/health/idle", s.handleIdle)
	mux.HandleFunc("/api/ws", s.handleAPIWS)
	mux.HandleFunc("/api/console", s.handleConsole)
	mux.HandleFunc("/api/sessions", s.handleSessions)
	mux.HandleFunc("/api/sessions/search", s.handleSessionSearch)
	mux.HandleFunc("/api/sessions/empty/count", s.handleSessionRead)
	mux.HandleFunc("/api/sessions/{session_id}/mutation-snapshot", s.handleSessionRead)
	mux.HandleFunc("/api/sessions/{session_id}/latest-descendant", s.handleSessionRead)
	mux.HandleFunc("/api/sessions/{session_id}/export", s.handleSessionRead)
	mux.HandleFunc("/api/sessions/stats", s.handleSessionStats)
	mux.HandleFunc("/api/sessions/import", s.handleSessionEdit)
	mux.HandleFunc("POST /api/sessions/bulk-delete", s.handleSessionCleanup)
	mux.HandleFunc("DELETE /api/sessions/empty", s.handleSessionCleanup)
	mux.HandleFunc("POST /api/sessions/owner-backfill", s.handleSessionCleanup)
	mux.HandleFunc("POST /api/sessions/prune", s.handleSessionCleanup)
	mux.HandleFunc("GET /api/profiles/sessions", s.handleProfileSessions)
	mux.HandleFunc("GET /api/profiles/sessions/sidebar", s.handleProfileSidebar)
	mux.HandleFunc("GET /api/profiles/projects/tree", s.handleProfileProjectTree)
	s.registerKanban(mux)
	s.registerCron(mux)
	s.registerProfiles(mux)
	mux.HandleFunc("POST /api/cron/fire", s.handleCronFire)
	mux.HandleFunc("POST /api/profiles/sessions/pull-requests", s.handleProfilePRs)
	mux.HandleFunc("/api/sessions/{session_id}/messages/around", s.handleSessionMessagesAround)
	mux.HandleFunc("/api/sessions/{session_id}/messages", s.handleSessionMessages)
	mux.HandleFunc("/api/sessions/{session_id}/timeline", s.handleSessionTimeline)
	mux.HandleFunc("/api/sessions/{session_id}", s.handleSessionDetail)
	if s.servesSpa {
		mux.HandleFunc("/", s.dashboard)
	}
	return mux
}

// Handler is a standalone mux for package tests that only need the routes
// (P10a health typography still uses this). Identity/idle 401 without a token.
func Handler() http.Handler {
	return (&Server{authRequired: false}).Handler()
}

// Addr is the bound host:port.
func (s *Server) Addr() string {
	if s == nil || s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// Host is the requested bind host (official typography uses this, not the resolved address).
func (s *Server) Host() string { return s.host }

// Port is the actual bound TCP port.
func (s *Server) Port() int {
	if s == nil || s.ln == nil {
		return 0
	}
	tcp, ok := s.ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0
	}
	return tcp.Port
}

// Wait blocks until the server exits, Interrupt fires, or SIGINT/SIGTERM arrives.
func (s *Server) Wait() error {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case err := <-s.errc:
		return err
	case <-sigCh:
		return s.Close()
	case <-s.interrupt:
		return s.Close()
	}
}

// Close shuts the listener down. Safe to call more than once.
func (s *Server) Close() error {
	if s == nil || s.http == nil {
		return nil
	}
	if s.serveCancel != nil {
		s.serveCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := s.http.Shutdown(ctx)
	if err == context.DeadlineExceeded {
		// A speculative TCP connection can sit in StateNew longer than
		// Shutdown's budget. Finish the explicitly requested close now.
		err = s.http.Close()
	} else if err != nil {
		_ = s.http.Close()
	}
	// Drain Serve's result if Wait was not used.
	select {
	case e := <-s.errc:
		if err == nil {
			err = e
		}
	default:
	}
	return err
}

// WriteReadySentinels writes official machine-parsed stdout lines for a
// headless serve, then the human listening typography.
func WriteReadySentinels(w interface{ Write([]byte) (int, error) }, host string, port int, headless bool) error {
	if headless {
		if _, err := fmt.Fprintf(w, "HERMES_BACKEND_READY port=%d\n", port); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(w, "HERMES_DASHBOARD_READY port=%d\n", port); err != nil {
		return err
	}
	if headless {
		_, err := fmt.Fprintf(w, "  Hermes backend listening on %s:%d\n", host, port)
		return err
	}
	_, err := fmt.Fprintf(w, "  Hermes Web UI → http://%s:%d\n", formatURLHost(host), port)
	return err
}

func formatURLHost(host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}
	return host
}

// WriteDesktopReadyFile writes official HERMES_DESKTOP_READY_FILE JSON when set.
func WriteDesktopReadyFile(port int) error {
	target := os.Getenv("HERMES_DESKTOP_READY_FILE")
	if target == "" {
		return nil
	}
	tmp := target + ".tmp"
	data := []byte(fmt.Sprintf(`{"port":%d}`, port))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}
