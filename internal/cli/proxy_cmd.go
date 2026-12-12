package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	for _, command := range []string{"proxy", "proxy status", "proxy providers", "proxy start"} {
		Register(command, cmdProxy)
	}
}

type proxyAdapter struct {
	name, display, hint string
}

var proxyAdapters = []proxyAdapter{
	{"nous", "Nous Portal", "hermes auth add nous"},
	{"xai", "xAI Grok OAuth", "hermes auth add xai-oauth --type oauth"},
}

func cmdProxy(c *Ctx) int {
	switch strArg(c, "proxy_command") {
	case "status":
		fmt.Fprint(c.Stdout, "Hermes proxy upstream adapters\n\n")
		for _, adapter := range proxyAdapters {
			value := "not logged in"
			if adapter.authenticated() {
				cred, err := adapter.credential(0, "")
				if err != nil {
					value = "credentials need attention (" + err.Error() + ")"
				} else {
					value = "ready"
					if cred.expires != "" {
						value += " (bearer expires " + peerDisplay(cred.expires) + ")"
					}
				}
			}
			fmt.Fprintf(c.Stdout, "  [%-8s] %s — %s\n", adapter.name, adapter.display, value)
		}
		fmt.Fprintln(c.Stdout, "\nStart the proxy with: hermes proxy start [--provider <name>]")
	case "providers":
		fmt.Fprintln(c.Stdout, "Available proxy upstream providers:")
		for _, adapter := range proxyAdapters {
			fmt.Fprintf(c.Stdout, "  %s  — %s\n", adapter.name, adapter.display)
		}
	case "start":
		name := cmp.Or(strArg(c, "provider"), "nous")
		for _, adapter := range proxyAdapters {
			if strings.EqualFold(strings.TrimSpace(name), adapter.name) {
				return adapter.start(c)
			}
		}
		fmt.Fprintf(c.Stderr, "Error: Unknown proxy upstream provider: %s. Available: nous, xai\n", pyval.Repr(name))
		return 2
	default:
		fmt.Fprint(c.Stderr, "hermes proxy — local OpenAI-compatible proxy that attaches your\nOAuth-authenticated provider credentials to outbound requests.\n\nSubcommands:\n  hermes proxy start [--provider nous|xai] [--host 127.0.0.1] [--port 8645]\n      Run the proxy in the foreground.\n  hermes proxy status\n      Show which upstream adapters are ready.\n  hermes proxy providers\n      List available upstream providers.\n\n")
	}
	return 0
}

func (a proxyAdapter) start(c *Ctx) int {
	if !a.authenticated() {
		fmt.Fprintf(c.Stderr, "Not logged into %s. Run `%s` first.\n", a.display, a.hint)
		return 2
	}
	host := strings.Trim(cmp.Or(strArg(c, "host"), "127.0.0.1"), "[]")
	port := cmp.Or(intArg(c, "port", 8645), 8645)
	address := net.JoinHostPort(host, strconv.Itoa(port))
	listener, err := net.Listen("tcp", address)
	if err != nil {
		fmt.Fprintf(c.Stderr, "proxy: failed to bind %s: %v\n", address, err)
		return 1
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(c.Stderr, "Starting Hermes proxy for %s\n  Listening on:  http://%s/v1\n  Forwarding to: (resolved per-request from your subscription)\n  Use any bearer token in the client — the proxy attaches your real credential.\n\nPress Ctrl+C to stop.\n", a.display, address)
	if err := a.serve(ctx, host, listener); err != nil {
		fmt.Fprintln(c.Stderr, "proxy: server stopped unexpectedly.")
		return 1
	}
	fmt.Fprintln(c.Stderr, "\nproxy: stopped")
	return 0
}

func (a proxyAdapter) serve(ctx context.Context, host string, listener net.Listener) error {
	srv := &http.Server{
		Handler: a.handler(host), ReadHeaderTimeout: 15 * time.Second, ReadTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	stopped := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stopped()
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
