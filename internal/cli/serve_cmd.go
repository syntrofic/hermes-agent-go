package cli

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/server"
)

// serveInterrupt, when set by tests, stops a loopback serve started via Run.
var serveInterrupt <-chan struct{}

var (
	serveStopMu   sync.Mutex
	serveStopCh   chan struct{}
	serveStopOnce sync.Once
)

func init() {
	Register("serve", cmdServe)
	Register("dashboard", cmdDashboard)
	Register("dashboard password", cmdDashboardPassword)
	Register("dashboard register", cmdDashboardRegister)
}

func cmdServe(c *Ctx) int {
	return cmdServeOrDashboard(c, "serve")
}

func cmdDashboard(c *Ctx) int {
	return cmdServeOrDashboard(c, "dashboard")
}

func cmdServeOrDashboard(c *Ctx, name string) int {
	tokenFile := strArg(c, "ssh_session_token_file")
	status := boolArg(c, "status")
	stop := boolArg(c, "stop")
	if tokenFile != "" && (status || stop) {
		// Official: raise SystemExit("...") from _dashboard_lifecycle_flags.
		fmt.Fprintln(c.Stderr, "--ssh-session-token-file cannot be used with --status or --stop")
		return 1
	}
	// Lifecycle flags win over start (official). --status is informational and
	// always exits 0.
	if status {
		return cmdServeStatus(c)
	}
	if stop {
		return cmdServeStop(c)
	}
	return cmdServeStart(c, name)
}

func cmdServeStatus(c *Ctx) int {
	rec := liveListeningRecord()
	if rec == nil {
		fmt.Fprintln(c.Stdout, "No hermes dashboard or serve processes running.")
		return 0
	}
	fmt.Fprintln(c.Stdout, "1 hermes dashboard/serve process(es) running:")
	cmd := rec.Argv
	if cmd == "" {
		cmd = "hermes " + rec.Mode
	}
	fmt.Fprintf(c.Stdout, "    PID %d [%s]: %s\n", rec.PID, rec.Mode, cmd)
	return 0
}

func cmdServeStop(c *Ctx) int {
	rec := liveListeningRecord()
	if rec == nil {
		fmt.Fprintln(c.Stdout, "No hermes dashboard processes running for this profile.")
		return 0
	}
	fmt.Fprintf(c.Stdout, "\n⟲ Stopping 1 dashboard process(es) (requested via --stop)\n")
	self := rec.PID == os.Getpid()
	if err := server.SignalStop(*rec); err != nil {
		fmt.Fprintf(c.Stdout, "    ✗ failed to stop PID %d: %s\n", rec.PID, err)
		return 1
	}
	if self {
		requestServeStop()
		fmt.Fprintf(c.Stdout, "    ✓ stopped PID %d\n", rec.PID)
		server.RemoveRecord()
		return 0
	}
	if !server.WaitPIDGone(rec.PID, 3*time.Second) {
		fmt.Fprintf(c.Stdout, "    ✗ failed to stop PID %d: still running\n", rec.PID)
		return 1
	}
	fmt.Fprintf(c.Stdout, "    ✓ stopped PID %d\n", rec.PID)
	server.RemoveRecord()
	return 0
}

func cmdServeStart(c *Ctx, name string) int {
	host := strArg(c, "host")
	if host == "" {
		host = "127.0.0.1"
	}
	// Non-loopback engages the auth gate inside server.Listen (refuses without providers).
	if rec := liveListeningRecord(); rec != nil {
		profile := gateway.ActiveProfileName()
		if profile == "" {
			profile = "default"
		}
		fmt.Fprintf(c.Stdout, "Hermes backend already running on this host: PID %d, port %d.\n", rec.PID, rec.Port)
		fmt.Fprintf(c.Stdout, "  Managing profile '%s': http://%s:%d/?profile=%s\n", profile, rec.Host, rec.Port, profile)
		return 0
	}
	port := intArg(c, "port", 9119)
	opts := server.Options{
		GatewayPlan:     dashboardGatewayPlan,
		ForwardCronFire: gatewayattach.ForwardCronFire,
		ProfileActions:  profileActions(),
		MutateSession:   dashboardSessionEdit,
		RunConsole:      consoleProcess,
		Host:            host,
		Port:            port,
		Role:            name, InitialProfile: strArg(c, "open_profile"),
		ServesSpa: name == "dashboard",
		Interrupt: mergeInterrupt(),
	}
	srv, err := server.Listen(opts)
	if err != nil {
		fmt.Fprintln(c.Stderr, "hermes "+name+":", err)
		return 1
	}
	actual := srv.Port()
	argv := "hermes " + name
	if host != "127.0.0.1" {
		argv += " --host " + host
	}
	if port != 9119 {
		argv += fmt.Sprintf(" --port %d", port)
	}
	if err := server.WriteRecord(server.Record{
		PID: os.Getpid(), Host: host, Port: actual, Mode: name, Argv: argv,
	}); err != nil {
		_ = srv.Close()
		fmt.Fprintln(c.Stderr, "hermes "+name+":", err)
		return 1
	}
	_ = server.WriteDesktopReadyFile(actual)
	if err := server.WriteReadySentinels(c.Stdout, host, actual, name == "serve"); err != nil {
		_ = srv.Close()
		server.RemoveRecord()
		return 1
	}
	if name == "dashboard" && !boolArg(c, "no_open") {
		openBrowser("http://" + net.JoinHostPort(host, fmt.Sprint(actual)) + "/")
	}
	err = srv.Wait()
	server.RemoveRecord()
	if err != nil {
		fmt.Fprintln(c.Stderr, "hermes "+name+":", err)
		return 1
	}
	return 0
}

func mergeInterrupt() <-chan struct{} {
	serveStopMu.Lock()
	serveStopOnce.Do(func() { serveStopCh = make(chan struct{}) })
	ch := serveStopCh
	interrupt := serveInterrupt
	serveStopMu.Unlock()
	out := make(chan struct{})
	go func() {
		select {
		case <-ch:
		case <-interrupt:
		}
		close(out)
	}()
	return out
}

func requestServeStop() {
	serveStopMu.Lock()
	defer serveStopMu.Unlock()
	if serveStopCh != nil {
		select {
		case <-serveStopCh:
		default:
			close(serveStopCh)
			serveStopCh = make(chan struct{})
			serveStopOnce = sync.Once{}
		}
	}
}

func liveListeningRecord() *server.Record {
	rec := server.LiveRecord()
	if rec == nil {
		return nil
	}
	if !loopbackHealthOK(rec.Host, rec.Port) {
		return nil
	}
	return rec
}

func loopbackHealthOK(host string, port int) bool {
	if !server.IsLoopbackHost(host) {
		return false
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get("http://" + net.JoinHostPort(host, fmt.Sprintf("%d", port)) + "/api/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
