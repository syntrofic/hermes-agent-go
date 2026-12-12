package webapp

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/server"
)

const (
	launchTTL  = 60
	socketTTL  = 30
	maxPending = 128
)

type grant struct {
	kind    string
	expires time.Time
}

type Dial func(context.Context, *websocket.Conn)

// Listener is a separate HTTP surface. Neither the credential nor these
// short-lived grants are understood by the native gateway listener.
type Listener struct {
	home, profile, dist, addr, origin string
	dial                              Dial
	api                               http.Handler
	connections                       *server.WebappConnections
	display                           *botdesktop.Bridge
	http                              *http.Server

	mu            sync.Mutex
	reason, token string
	closed        bool
	epoch         uint64
	pending       map[[32]byte]grant
	sockets       map[*websocket.Conn]context.CancelFunc
}

// Start reports local webapp failures via status without stopping the native
// gateway. Missing or rebuilt assets are picked up without a gateway restart.
func Start(ctx context.Context, home string, dial Dial) *Listener {
	l := &Listener{home: home, profile: "default", dist: Dist(), dial: dial, pending: make(map[[32]byte]grant), sockets: make(map[*websocket.Conn]context.CancelFunc)}
	if filepath.Base(filepath.Dir(home)) == "profiles" {
		l.profile = filepath.Base(home)
	}
	settings := ReadSettings(home)
	if !settings.Enabled {
		return l
	}
	host := settings.Host
	if host == "localhost" {
		host = "127.0.0.1"
	}
	l.addr = net.JoinHostPort(host, strconv.Itoa(settings.Port))
	ln, err := net.Listen("tcp", l.addr)
	if err != nil {
		l.reason = fmt.Sprintf("could not bind the Webapp at %s (%s)", l.addr, err)
		return l
	}
	token, err := credential(home, false)
	if err != nil {
		_ = ln.Close()
		l.reason = err.Error()
		return l
	}
	l.token = token
	l.origin = "http://" + l.addr
	l.display = botdesktop.NewBridge(home, l.addr, l.origin)
	authorized := func(value string) bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.authorized(value)
	}
	l.api = server.WebappReadAPI(l.addr, home, authorized)
	l.connections = server.NewWebappConnections(home, l.addr, authorized)
	l.http = &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 64 << 10,
		Handler: l,
	}
	go func() {
		if err := l.http.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			l.mu.Lock()
			l.reason = "Webapp listener stopped: " + err.Error()
			l.mu.Unlock()
		}
	}()
	return l
}

func (l *Listener) Close() {
	if l == nil || l.http == nil {
		return
	}
	l.mu.Lock()
	l.closed = true
	l.token = ""
	l.revoke()
	l.mu.Unlock()
	_ = l.http.Close()
}

func (l *Listener) revoke() int {
	l.epoch++
	if l.connections != nil {
		l.connections.Revoke()
	}
	clear(l.pending)
	count := len(l.sockets) + l.display.Revoke()
	for conn, cancel := range l.sockets {
		cancel()
		_ = conn.CloseNow()
		delete(l.sockets, conn)
	}
	return count
}

func (l *Listener) authorized(value string) bool {
	return !l.closed && l.token != "" && subtle.ConstantTimeCompare([]byte(l.token), []byte(value)) == 1
}

func (l *Listener) mint(kind string, ttl int) (string, error) {
	now := time.Now()
	for key, g := range l.pending {
		if !now.Before(g.expires) {
			delete(l.pending, key)
		}
	}
	if len(l.pending) >= maxPending {
		return "", errors.New("Too many pending Webapp windows; try again shortly")
	}
	ticket := secret()
	l.pending[sha256.Sum256([]byte(ticket))] = grant{kind, now.Add(time.Duration(ttl) * time.Second)}
	return ticket, nil
}

func (l *Listener) redeem(ticket, kind string) bool {
	if l.closed || !tokenShape.MatchString(ticket) {
		return false
	}
	key := sha256.Sum256([]byte(ticket))
	g, ok := l.pending[key]
	if !ok || g.kind != kind {
		return false
	}
	delete(l.pending, key)
	return time.Now().Before(g.expires)
}

// Control must be called only for the profile owner's private control peer.
func (l *Listener) Control(verb string, params map[string]any) (map[string]any, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, errors.New("The Webapp is stopping")
	}
	serving := l.http != nil && l.reason == ""
	if verb == "webapp-sign-out" {
		replacement, err := credential(l.home, true)
		if err != nil {
			return nil, err
		}
		if serving {
			l.token = replacement
		}
		return map[string]any{"signed_out": true, "serving": serving, "sign_in_gate": false, "connections_closed": l.revoke()}, nil
	}
	state := "off"
	reason := l.reason
	var address, why any
	if serving {
		reason = Missing(l.dist)
	}
	if reason != "" {
		state = "unavailable"
		why = reason
	} else if serving {
		state = "serving"
		address = l.origin
	}
	if verb == "webapp-status" {
		return map[string]any{"state": state, "url": address, "reason": why}, nil
	}
	if verb != "webapp-launch" {
		return nil, errors.New("unknown Webapp verb")
	}
	if state == "off" {
		return nil, errors.New("The Webapp is off. Set webapp.enabled: true in config.yaml and restart the gateway.")
	}
	if state != "serving" {
		return nil, fmt.Errorf("The Webapp is unavailable: %s", reason)
	}
	var query string
	if p := params["profile"]; p != nil {
		if p != l.profile {
			return nil, errors.New("profile_scope_mismatch")
		}
		query = "&query=" + url.QueryEscape("?profile="+l.profile)
	}
	ticket, err := l.mint("window", launchTTL)
	if err != nil {
		return nil, err
	}
	return map[string]any{"url": l.origin + "/webapp/launch#ticket=" + ticket + query, "private": true, "expires_in_seconds": launchTTL}, nil
}
