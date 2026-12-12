package gatewayattach

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"sync"
	"time"
)

// TicketStore is official gateway.runtime_bootstrap.TicketStore (mint/redeem).
type TicketStore struct {
	InstanceID string
	ProfileIDs map[string]struct{}

	mu      sync.Mutex
	entries map[string]ticketEntry
	clients int
	lastUse time.Time
}

type ticketEntry struct {
	expires time.Time
	grant   map[string]any
}

const ticketTTL = 30 * time.Second

// NewTicketStore builds a store for the given instance and profile ids.
func NewTicketStore(instanceID string, profileIDs []string) *TicketStore {
	m := map[string]struct{}{}
	for _, p := range profileIDs {
		m[p] = struct{}{}
	}
	return &TicketStore{InstanceID: instanceID, ProfileIDs: m, entries: map[string]ticketEntry{}, lastUse: time.Now()}
}

// Mint is TicketStore.mint.
func (s *TicketStore) Mint(profileID, subject, purpose, scope string) (string, error) {
	if s == nil {
		return "", fmt.Errorf("PermissionError: authenticated runtime bootstrap unavailable")
	}
	if _, ok := s.ProfileIDs[profileID]; !ok || subject == "" {
		return "", fmt.Errorf("PermissionError: bootstrap binding rejected")
	}
	if purpose == "" {
		purpose = "interactive"
	}
	if scope == "" {
		scope = "profile"
	}
	if scope != "profile" && scope != "host" {
		return "", fmt.Errorf("PermissionError: bootstrap binding rejected")
	}
	if scope == "host" && purpose != "interactive" {
		return "", fmt.Errorf("PermissionError: bootstrap binding rejected")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, e := range s.entries {
		if !e.expires.After(now) {
			delete(s.entries, k)
		}
	}
	if len(s.entries) >= 1024 {
		return "", fmt.Errorf("PermissionError: bootstrap capacity exhausted")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw)
	key := sha256Hex(ticket)
	s.lastUse = now
	s.entries[key] = ticketEntry{
		expires: now.Add(ticketTTL),
		grant: map[string]any{
			"instance_id": s.InstanceID,
			"profile_id":  profileID,
			"subject":     subject,
			"purpose":     purpose,
			"scope":       scope,
		},
	}
	return ticket, nil
}

// Redeem is TicketStore.redeem (single-use).
func (s *TicketStore) Redeem(ticket, profileID, purpose string) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sha256Hex(ticket)
	e, ok := s.entries[key]
	if !ok {
		return nil, fmt.Errorf("PermissionError: invalid bootstrap ticket")
	}
	if !e.expires.After(time.Now()) {
		delete(s.entries, key)
		return nil, fmt.Errorf("PermissionError: expired bootstrap ticket")
	}
	if e.grant["profile_id"] != profileID || e.grant["purpose"] != purpose {
		return nil, fmt.Errorf("PermissionError: bootstrap binding rejected")
	}
	delete(s.entries, key)
	out := map[string]any{}
	for k, v := range e.grant {
		out[k] = v
	}
	return out, nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// OwnerConfig configures a local control-socket owner for tests and ensure spawn.
type OwnerConfig struct {
	Home          string
	ProfileID     string
	InstanceID    string
	APIOrigin     string
	Tickets       *TicketStore // nil → identify works, session-ticket refused
	IdentifyExtra map[string]any
}

// Owner is a local AF_UNIX control server (subset of GatewayControlServer).
type Owner struct {
	cfg           OwnerConfig
	ln            net.Listener
	mu            sync.Mutex
	done          chan struct{}
	cleanup       func()
	stopRuntime   func()
	webappControl func(string, map[string]any) (map[string]any, error)
	cronFire      func(map[string]any) map[string]any
}

// StartOwner listens on home/gateway.sock (0700) and serves identify + session-ticket.
func StartOwner(cfg OwnerConfig) (*Owner, error) {
	// Darwin's /var is a symlink to /private/var. The address length and
	// fallback directory hash must use the same path used by discovery.
	if err := os.MkdirAll(cfg.Home, 0700); err != nil {
		return nil, err
	}
	dir, err := canonicalHome(cfg.Home)
	if err != nil {
		return nil, err
	}
	cfg.Home = dir
	ln, cleanup, err := listenControl(cfg.Home)
	if err != nil {
		return nil, err
	}
	if cfg.InstanceID == "" {
		cfg.InstanceID = "owner"
	}
	if cfg.ProfileID == "" {
		cfg.ProfileID = cfg.Home
	}
	if cfg.APIOrigin == "" {
		cfg.APIOrigin = "http://127.0.0.1:8765"
	}
	o := &Owner{cfg: cfg, ln: ln, done: make(chan struct{}), cleanup: cleanup}
	go o.serve()
	return o, nil
}

// Stop closes the listener.
func (o *Owner) Stop() {
	o.mu.Lock()
	defer o.mu.Unlock()
	select {
	case <-o.done:
		return
	default:
		close(o.done)
	}
	_ = o.ln.Close()
	if o.stopRuntime != nil {
		o.stopRuntime()
	}
	o.cleanup()
}

func (o *Owner) serve() {
	for {
		conn, err := o.ln.Accept()
		if err != nil {
			select {
			case <-o.done:
				return
			default:
				continue
			}
		}
		go o.handle(conn)
	}
}

func (o *Owner) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	raw, err := readLineLimited(conn, time.Now().Add(5*time.Second), 65536)
	if err != nil {
		return
	}
	line := raw
	for i, b := range raw {
		if b == '\n' {
			line = raw[:i]
			break
		}
	}
	var req map[string]any
	if json.Unmarshal(line, &req) != nil {
		return
	}
	resp := o.dispatch(req, conn)
	b, _ := json.Marshal(resp)
	b = append(b, '\n')
	_, _ = conn.Write(b)
}

func (o *Owner) dispatch(req map[string]any, conn net.Conn) map[string]any {
	id := req["id"]
	verb, _ := req["verb"].(string)
	base := map[string]any{"protocol": 1, "ok": true}
	if id != nil {
		base["id"] = id
	}
	switch verb {
	case "cron-fire":
		uid, ok := peerUID(conn)
		if !ok || uid != os.Getuid() || o.cronFire == nil {
			return map[string]any{"protocol": 1, "ok": false, "error": "cron fire unavailable", "id": id}
		}
		params, _ := req["params"].(map[string]any)
		base["result"] = o.cronFire(params)
		return base
	case "identify":
		base["result"] = o.identifyPayload()
		return base
	case "webapp-status", "webapp-launch", "webapp-sign-out":
		uid, known := peerUID(conn)
		result, err := o.browserControl(req, verb, uid, known)
		if err != nil {
			return map[string]any{"protocol": 1, "ok": false, "error": err.Error(), "id": id}
		}
		base["result"] = result
		return base
	case "session-ticket":
		result, err := o.sessionTicket(req, conn)
		if err != nil {
			return map[string]any{"protocol": 1, "ok": false, "error": err.Error(), "id": id}
		}
		base["result"] = result
		return base
	default:
		return map[string]any{"protocol": 1, "ok": false, "error": fmt.Sprintf("unknown verb: %q", verb), "id": id}
	}
}

func (o *Owner) identifyPayload() map[string]any {
	p := map[string]any{
		"runtime_protocol": 1,
		"state":            "ready",
		"served_profiles":  []any{map[string]any{"home": o.cfg.Home, "profile_id": o.cfg.ProfileID}},
		"capabilities":     []any{"session-authority-v1"},
		"authority_epoch":  1,
		"instance_id":      o.cfg.InstanceID,
		"api_origin":       o.cfg.APIOrigin,
		"supervisor":       "none",
	}
	for k, v := range o.cfg.IdentifyExtra {
		p[k] = v
	}
	return p
}

func (o *Owner) sessionTicket(req map[string]any, conn net.Conn) (map[string]any, error) {
	if o.cfg.Tickets == nil {
		return nil, fmt.Errorf("PermissionError: authenticated runtime bootstrap unavailable")
	}
	uid, ok := peerUID(conn)
	if !ok || uid != os.Getuid() {
		// Path checks already passed for connect; still require same uid when available.
		if ok {
			return nil, fmt.Errorf("PermissionError: authenticated runtime bootstrap unavailable")
		}
	}
	params, _ := req["params"].(map[string]any)
	if params == nil {
		return nil, fmt.Errorf("PermissionError: invalid bootstrap parameters")
	}
	profileID, _ := params["profile_id"].(string)
	instanceID, _ := params["instance_id"].(string)
	purpose, _ := params["purpose"].(string)
	scope, _ := params["scope"].(string)
	if instanceID != o.cfg.Tickets.InstanceID {
		return nil, fmt.Errorf("PermissionError: stale runtime instance")
	}
	subject := fmt.Sprintf("uid:%d", os.Getuid())
	ticket, err := o.cfg.Tickets.Mint(profileID, subject, purpose, scope)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ticket":             ticket,
		"expires_in_seconds": 30,
		"instance_id":        o.cfg.Tickets.InstanceID,
		"profile_id":         profileID,
		"runtime_protocol":   1,
	}, nil
}
