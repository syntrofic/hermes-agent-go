package gatewayattach

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	profile "github.com/syntrofic/hermes-agent-go/internal/home"
	api "github.com/syntrofic/hermes-agent-go/internal/server"
	"github.com/syntrofic/hermes-agent-go/internal/tuigateway"
	"github.com/syntrofic/hermes-agent-go/internal/webapp"
)

// StartRuntime binds an ephemeral loopback endpoint before publishing the
// control socket. Both listeners share the same instance and ticket store.
func StartRuntime(dir string) (*Owner, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	home, err := gatewayProfileHome(dir)
	if err != nil {
		return nil, err
	}
	if current, e := gatewayProfileHome(profile.Dir()); e != nil || current != home {
		return nil, errors.New("runtime must be started in its own profile")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := listener.Addr().String()
	instance := tuigateway.NewReplayEpoch()
	tickets := NewTicketStore(instance, []string{home})
	displayBridge := botdesktop.NewBridge(home, addr, "")
	ctx, cancel := context.WithCancel(context.Background())
	var authority *tuigateway.Authority
	native := api.NativeReadAPI(addr, home, func(ticket string) bool {
		_, err := tickets.Redeem(ticket, home, "native-http")
		return err == nil
	})
	server := &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 64 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/display/ws" {
				displayBridge.ServeHTTP(w, r)
				return
			}
			if r.URL.Path != "/api/ws" {
				native.ServeHTTP(w, r)
				return
			}
			if r.Method != "GET" || r.Host != addr || len(r.Header.Values("Origin")) != 0 || r.URL.RawQuery != "" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			var ticket string
			matches, protocols := 0, 0
			for _, header := range r.Header.Values("Sec-WebSocket-Protocol") {
				for _, value := range strings.Split(header, ",") {
					value = strings.TrimSpace(value)
					if value == WSProtocol {
						protocols++
					}
					if raw, ok := strings.CutPrefix(value, WSTicketPrefix); ok {
						ticket = raw
						matches++
					}
				}
			}
			if protocols != 1 || matches != 1 || ticket == "" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if _, err := tickets.Redeem(ticket, home, "interactive"); err != nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{WSProtocol}})
			if err != nil {
				return
			}
			defer ws.CloseNow()
			tickets.connected()
			defer tickets.disconnected()
			conn := tuigateway.Conn{Authority: authority, Epoch: instance, Heartbeat: true, ClientActivity: true, GatewayPing: true}
			conn.LocalOperator = true
			conn.ServeWebSocket(displayBridge.Admit(r.Context()), ws)
		}),
	}
	// Reserve the private control socket before advancing the epoch. Delay
	// identify and ticket responses until the authority has opened the store.
	control, cleanup, err := listenControl(home)
	if err != nil {
		cancel()
		listener.Close()
		return nil, err
	}
	authority, err = tuigateway.NewAuthority(ctx, home, instance)
	if err != nil {
		cancel()
		control.Close()
		cleanup()
		listener.Close()
		return nil, err
	}
	cfg := OwnerConfig{Home: home, ProfileID: home, InstanceID: instance, APIOrigin: "http://" + addr, Tickets: tickets, IdentifyExtra: map[string]any{"authority_epoch": authority.Epoch}}
	owner := &Owner{cfg: cfg, ln: control, cleanup: cleanup, done: make(chan struct{})}
	browser := webapp.Start(ctx, home, func(ctx context.Context, ws *websocket.Conn) {
		tickets.connected()
		defer tickets.disconnected()
		conn := tuigateway.Conn{Authority: authority, Epoch: instance, Heartbeat: true, ClientActivity: true, GatewayPing: true}
		conn.ServeWebSocket(ctx, ws)
	})
	owner.webappControl = browser.Control
	owner.cronFire = cronFireVerb(ctx, home, tickets)
	owner.stopRuntime = func() { cancel(); displayBridge.Revoke(); browser.Close(); _ = server.Close(); authority.Close() }
	go owner.serve()
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			owner.Stop()
		}
	}()
	return owner, nil
}
