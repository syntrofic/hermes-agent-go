package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayctl"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

type gatewayActions struct {
	plan     func() map[string]any
	start    func(name string, args []string) (*proc.Process, error)
	mu       sync.Mutex
	restarts map[string]int
}

func (s *Server) registerGatewayActions(mux *http.ServeMux) {
	for _, verb := range []string{"start", "stop", "restart", "migrate"} {
		mux.HandleFunc("POST /api/gateway/"+verb, func(w http.ResponseWriter, r *http.Request) { s.gatewayAction(w, r, verb) })
	}
	mux.HandleFunc("POST /api/gateway/drain", s.gatewayDrain)
	mux.HandleFunc("GET /api/gateway/migrate/backends/status", s.handleBackendMigrationStatus)
	mux.HandleFunc("GET /api/gateway/migrate/plan", func(w http.ResponseWriter, r *http.Request) {
		if !s.requireToken(w, r) {
			return
		}
		if s.gatewayActions.plan == nil {
			writeJSON(w, 503, map[string]string{"detail": "Gateway migration planner unavailable"})
			return
		}
		writeJSON(w, 200, s.gatewayActions.plan())
	})
}

func (actions *gatewayActions) spawn(name string, args []string) (int, error) {
	actions.mu.Lock()
	defer actions.mu.Unlock()
	key := strings.Join(args, "\x00")
	if pid := actions.restarts[key]; pid > 0 {
		return pid, nil
	}
	start := actions.start
	if start == nil {
		start = spawnGatewayChild
	}
	child, err := start(name, args)
	if err != nil {
		return 0, err
	}
	if name == "gateway-restart" {
		if actions.restarts == nil {
			actions.restarts = map[string]int{}
		}
		actions.restarts[key] = child.Pid
	}
	go func() {
		_, _ = child.Wait()
		if name == "gateway-restart" {
			actions.mu.Lock()
			delete(actions.restarts, key)
			actions.mu.Unlock()
		}
	}()
	return child.Pid, nil
}

// Only the current executable is launched. Arguments come exclusively from
// validated profile names and the fixed gateway verbs below, never a shell.
func spawnGatewayChild(name string, args []string) (*proc.Process, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(home.Dir(), "logs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	st, err := os.Lstat(dir)
	path := filepath.Join(dir, name+".log")
	if err != nil || !st.IsDir() || !dashboardFileAllowed(path) {
		return nil, errors.New("unsafe gateway action log")
	}
	log, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	if _, err := fmt.Fprintf(log, "\n=== %s started %s ===\n", name, time.Now().Format("2006-01-02 15:04:05")); err != nil {
		return nil, err
	}
	env := proc.HermesSubprocessEnv(nil, false)
	delete(env, EnvSessionToken)
	cmd := proc.Cmd{Argv: append([]string{executable}, args...), Setsid: true, Env: proc.EnvList(env)}
	return proc.StartWithOutput(context.Background(), cmd, log, log)
}

func gatewayActionProfile(w http.ResponseWriter, r *http.Request) (dashboardScope, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("profile"))
	if strings.EqualFold(raw, "default") {
		return dashboardScope{Name: "default", Home: home.DefaultRoot()}, true
	}
	return dashboardRequestScope(w, r, nil)
}

func gatewayState(root string) map[string]any {
	path := filepath.Join(root, "gateway_state.json")
	if !dashboardFileAllowed(path) {
		return nil
	}
	data, err := os.ReadFile(path)
	var result map[string]any
	if err != nil || json.Unmarshal(data, &result) != nil {
		return nil
	}
	return result
}

func dashboardGatewayBusy(root string) int {
	state := gatewayctl.Query(root, "active-work", nil, 900*time.Millisecond)
	if _, ok := state["active_work"].([]any); !ok {
		if !gateway.ProbeHome(root).Running {
			return 0
		}
		st, err := os.Stat(filepath.Join(root, "gateway_state.json"))
		if err != nil || time.Since(st.ModTime()) > 2*time.Minute {
			return 0
		}
		state = gatewayState(root)
	}
	work, _ := state["active_work"].([]any)
	count, _ := state["active_agents"].(float64)
	return max(0, len(work), int(count))
}

func gatewayServes(name string) bool {
	root := home.DefaultRoot()
	if name == "default" || !gateway.ProbeHome(root).Running {
		return false
	}
	profiles, _ := gatewayState(root)["served_profiles"].([]any)
	return slices.Contains(profiles, any(name))
}

func gatewayStartRefusal(scope dashboardScope, served bool) string {
	if scope.Name == "default" {
		return ""
	}
	snap := gateway.ProbeHome(scope.Home)
	if snap.Running {
		return ""
	}
	cfg, _ := config.LoadUser(filepath.Join(scope.Home, "config.yaml"))
	if cfgGet(cfg, "gateway", "standalone") == true && !served {
		return ""
	}
	if served {
		return fmt.Sprintf("The default gateway already serves profile '%s' as a multiplexer; start it from the default profile instead of a separate gateway for this profile.", scope.Name)
	}
	for _, system := range []bool{false, true} {
		if system && runtime.GOOS != "linux" {
			continue
		}
		manager := gateway.NewSupervisor(system)
		manager.ProfileHome = scope.Home
		if st, err := os.Lstat(manager.Path()); err == nil && st.Mode().IsRegular() {
			return ""
		}
	}
	return fmt.Sprintf("Profile '%s' does not get a gateway of its own: one host gateway serves every profile. Install or start it from the default profile (hermes gateway install), or fold an existing per-profile fleet with %s; %s starts a separate one anyway.", scope.Name, "`hermes gateway migrate --multiplex`", "`hermes -p "+scope.Name+" gateway install --force`")
}

func (s *Server) gatewayAction(w http.ResponseWriter, r *http.Request, verb string) {
	if !s.requireToken(w, r) {
		return
	}
	args := []string{"gateway", "migrate", "--multiplex", "--yes"}
	if verb != "migrate" {
		interrupt := verb == "restart"
		if q := r.URL.Query(); verb == "stop" && q.Has("interrupt") {
			var err error
			interrupt, err = parseFastAPIBool(q.Get("interrupt"))
			if err != nil {
				writeJSON(w, 422, fastapiBoolParse("interrupt", q.Get("interrupt")))
				return
			}
		}
		scope, ok := gatewayActionProfile(w, r)
		if !ok {
			return
		}
		served := gatewayServes(scope.Name)
		if verb == "start" {
			if detail := gatewayStartRefusal(scope, served); detail != "" {
				writeJSON(w, 409, map[string]string{"detail": detail})
				return
			}
		}
		if verb == "stop" && !interrupt {
			n := dashboardGatewayBusy(scope.Home)
			if n == 0 && served {
				n = dashboardGatewayBusy(home.DefaultRoot())
			}
			if n > 0 {
				detail := fmt.Sprintf("Refusing to stop the gateway: %[1]d live session(s) would be interrupted.\n  • %[1]d active agent run(s) (this gateway does not name them)\n  Let them finish, or interrupt them deliberately:\n    POST /api/gateway/stop?interrupt=true   # interrupts %[1]d live session(s)", n)
				writeJSON(w, 409, map[string]string{"detail": detail})
				return
			}
		}
		name := scope.Name
		if verb == "restart" && served && !gateway.ProbeHome(scope.Home).Running {
			name = "default"
		}
		args = []string{"-p", name, "gateway", verb}
		if interrupt {
			args = append(args, "--interrupt")
		}
	}
	name := "gateway-" + verb
	pid, err := s.gatewayActions.spawn(name, args)
	if err != nil {
		msg := "Failed to " + verb + " gateway"
		if verb == "migrate" {
			msg = "Failed to start gateway migration"
		}
		writeJSON(w, 500, map[string]string{"detail": msg})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "name": name, "pid": pid})
}
