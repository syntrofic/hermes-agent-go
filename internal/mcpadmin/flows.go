package mcpadmin

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Flows is scoped to one local dashboard or authenticated RPC transport.
// Each flow is additionally bound to the resolved profile and server name.
type Flows struct {
	mu       sync.Mutex
	sessions map[string]*flow
	closed   bool
}
type flow struct {
	id, root, name, entry, status, authURL, cause string
	created                                       time.Time
	ctx                                           context.Context
	cancel                                        context.CancelFunc
	pkce                                          *pkce
	received                                      bool
	tools                                         []Response
}

func (f *flow) active() bool { return f.status != "approved" && f.status != "error" }
func (f *flow) end(msg string) {
	if !f.active() {
		return
	}
	f.cause = msg
	f.status = "error"
	if msg == "" {
		f.status = "approved"
	}
	f.cancel()
}
func (f *flow) snapshot() Response {
	return Response{"flow_id": f.id, "server_name": f.name, "status": f.status, "authorization_url": optional(f.authURL), "error": optional(f.cause)}
}
func (fs *Flows) gc() {
	for id, f := range fs.sessions {
		if time.Since(f.created) > 15*time.Minute {
			f.end("OAuth session expired")
			delete(fs.sessions, id)
		}
	}
}
func (fs *Flows) Close() {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.closed = true
	for _, f := range fs.sessions {
		f.end("OAuth connection closed")
	}
	fs.sessions = nil
}
func (fs *Flows) reserve(p Scope, name, entry string) (*flow, *Failure) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.gc()
	if fs.closed {
		return nil, failure(5024, "MCP connection closed")
	}
	if fs.sessions == nil {
		fs.sessions = map[string]*flow{}
	}
	root := canonical(p.Home)
	count, limit := 0, 12
	if p.Dashboard {
		limit = 8
	}
	for _, other := range fs.sessions {
		if !other.active() {
			continue
		}
		count++
		if other.root == root && other.name == name {
			return nil, &Failure{5024, 409, fmt.Sprintf("MCP OAuth for '%s' is already in progress", name)}
		}
	}
	if count >= limit {
		return nil, &Failure{5024, 429, "Too many MCP OAuth flows are already in progress"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	f := &flow{id: noise(24), root: root, name: name, status: "starting", entry: entry, created: time.Now(), ctx: ctx, cancel: cancel, tools: []Response{}}
	fs.sessions[f.id] = f
	context.AfterFunc(ctx, func() { fs.mu.Lock(); defer fs.mu.Unlock(); f.end("Timed out waiting for MCP OAuth callback") })
	return f, nil
}

const redirectMessage = "client_redirect_uri must be a loopback http URL like http://127.0.0.1:<port>/callback"

func (fs *Flows) receiver(p Scope, f *flow, oauth Response, redirect string) (string, error) {
	if redirect != "" {
		u, e := url.Parse(redirect)
		if e != nil || u.Scheme != "http" || u.User != nil || u.Port() == "" || !(u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1") {
			return "", errors.New(redirectMessage)
		}
		port, err := strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 {
			return "", errors.New(redirectMessage)
		}
		if u.Path == "" {
			u.Path = "/callback"
		}
		u.RawQuery = ""
		u.Fragment = ""
		return u.String(), nil
	}
	host, port := "127.0.0.1", "0"
	if txt(oauth["client_id"]) != "" && oauth["redirect_port"] != nil {
		port = fmt.Sprint(oauth["redirect_port"])
		if h := txt(oauth["redirect_host"]); h != "" {
			host = h
		}
		n, e := strconv.Atoi(port)
		if !loopback(host) || e != nil || n < 1 || n > 65535 {
			return "", errors.New(redirectMessage)
		}
	}
	ln, e := net.Listen("tcp", net.JoinHostPort(host, port))
	if e != nil {
		return "", errors.New("could not start local MCP OAuth callback")
	}
	addr := net.JoinHostPort(host, strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Host != addr || !(r.URL.Path == "/callback" || r.URL.Path == "/") {
			http.NotFound(w, r)
			return
		}
		fs.Callback(w, f.name, f.id, r.URL.Query())
	})
	go func() { _ = server.Serve(ln) }()
	context.AfterFunc(f.ctx, func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	})
	return "http://" + addr + "/callback", nil
}

func (fs *Flows) Start(ctx context.Context, p Scope, name, redirect string) (Response, *Failure) {
	if !p.Allowed() {
		return nil, failure(4001, "MCP is disabled in safe mode")
	}
	st, err := p.load()
	if err != nil {
		return nil, err
	}
	x, err := st.entry(name, true)
	if err != nil {
		return nil, err
	}
	srv := st.server(name, x)
	if srv.URL == "" {
		return nil, failure(4001, "stdio servers authenticate via env keys, not OAuth")
	}
	if len(srv.Headers) > 0 && srv.Auth != "oauth" {
		if p.Dashboard {
			return nil, failure(4001, "This server uses header/API-key auth, not OAuth")
		}
		return nil, failure(4001, "this server uses header/API-key auth, not OAuth")
	}
	env := p.env()
	srv = mcp.Interpolate(srv, env)
	if mcp.UnresolvedRemoteRefs(srv) != "" {
		return nil, failure(4001, "unresolved MCP environment variable")
	}
	target, e := url.Parse(srv.URL)
	if e != nil || target.User != nil || target.Fragment != "" || target.RawQuery != "" {
		return nil, failure(4001, "invalid MCP OAuth resource")
	}
	f, err := fs.reserve(p, name, pyval.JSONDumps(x))
	if err != nil {
		return nil, err
	}
	oauth := mcp.OAuthCFG(x)
	uri, e := fs.receiver(p, f, oauth, redirect)
	auth := &pkce{name: name, resource: srv.URL, state: noise(32), verifier: noise(64), redirect: uri}
	var link string
	if e == nil {
		setup, cancel := context.WithTimeout(f.ctx, 30*time.Second)
		stop := context.AfterFunc(ctx, cancel)
		link, e = auth.prepare(setup, oauth, env)
		stop()
		cancel()
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if e != nil {
		f.end(e.Error())
	}
	if !f.active() {
		if p.Dashboard {
			return f.snapshot(), nil
		}
		code := 5024
		if f.cause == redirectMessage {
			code = 4001
		}
		return nil, failure(code, f.cause)
	}
	f.pkce = auth
	f.authURL = link
	f.status = "authorization_required"
	if p.Dashboard {
		return f.snapshot(), nil
	}
	return Response{"ok": true, "session_id": f.id, "auth_url": link, "flow": "pkce"}, nil
}

func (fs *Flows) HTTPFlow(id string, cancel bool) (Response, *Failure) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.gc()
	f := fs.sessions[id]
	if cancel {
		status := "expired"
		if f != nil {
			f.end("Cancelled by user")
			status = f.status
		}
		return Response{"ok": true, "status": status}, nil
	}
	if f == nil {
		return nil, failure(4064, "OAuth flow not found or expired")
	}
	row := f.snapshot()
	row["tools"] = f.tools
	return row, nil
}
func (fs *Flows) RPC(p Scope, op, name, id string, in Response) Response {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.gc()
	f := fs.sessions[id]
	fail := func(msg string) Response {
		if op == "oauth.poll" {
			return Response{"ok": true, "status": "error", "error_message": msg}
		}
		return Response{"ok": false, "error_message": msg}
	}
	if f == nil {
		return fail("OAuth session not found or expired")
	}
	if f.name != name {
		return fail("server name mismatch for session")
	}
	if f.root != canonical(p.Home) {
		return fail("profile mismatch for session")
	}
	switch op {
	case "oauth.cancel":
		f.end("OAuth cancelled by user")
		return Response{"ok": true, "status": f.status}
	case "oauth.callback":
		if err := fs.deliver(f, txt(in["code"]), txt(in["state"]), txt(in["error"]), txt(in["iss"])); err != nil {
			return fail(err.Error())
		}
		return Response{"ok": true, "session_id": id}
	}
	status := f.status
	if f.active() {
		status = "pending"
	}
	row := Response{"ok": true, "session_id": id, "status": status, "auth_url": optional(f.authURL), "error_message": optional(f.cause)}
	if status == "approved" {
		row["tools"] = f.tools
	}
	return row
}

func (fs *Flows) Callback(w http.ResponseWriter, name, id string, q url.Values) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.gc()
	var f *flow
	for _, candidate := range fs.sessions {
		if candidate.name == name && (id == "" || candidate.id == id) && candidate.status == "authorization_required" && candidate.pkce != nil && subtle.ConstantTimeCompare([]byte(candidate.pkce.state), []byte(q.Get("state"))) == 1 {
			f = candidate
			break
		}
	}
	if f == nil {
		w.WriteHeader(404)
		fmt.Fprint(w, "<h1>OAuth flow expired</h1><p>Return to Hermes and try again.</p>")
		return
	}
	for _, key := range []string{"code", "state", "error", "iss"} {
		if len(q[key]) > 1 {
			w.WriteHeader(400)
			return
		}
	}
	if err := fs.deliver(f, q.Get("code"), q.Get("state"), q.Get("error"), q.Get("iss")); err != nil {
		code := 400
		if f.received {
			code = 409
		}
		w.WriteHeader(code)
		fmt.Fprint(w, "<h1>OAuth callback rejected</h1><p>The callback was invalid or already used.</p>")
		return
	}
	if q.Get("error") != "" {
		w.WriteHeader(400)
		fmt.Fprint(w, "<h1>Authorization failed</h1><p>Return to Hermes for details.</p>")
		return
	}
	fmt.Fprint(w, "<h1>Authorization received</h1><p>You can close this tab and return to Hermes.</p>")
}
func (fs *Flows) deliver(f *flow, code, state, problem, issuer string) error {
	if f.received || !f.active() {
		return errors.New("OAuth callback already received")
	}
	if f.pkce == nil || subtle.ConstantTimeCompare([]byte(state), []byte(f.pkce.state)) != 1 {
		return errors.New("OAuth callback state mismatch")
	}
	if (issuer != "" || f.pkce.requireIssuer) && issuer != f.pkce.issuer {
		return errors.New("OAuth callback issuer mismatch")
	}
	if code == "" && problem == "" || len(code) > 16384 {
		return errors.New("OAuth callback did not include code or error")
	}
	f.received = true
	if problem != "" {
		f.end("OAuth authorization failed")
		return nil
	}
	go fs.finish(f, code)
	return nil
}

func (fs *Flows) finish(f *flow, code string) {
	tokens, e := f.pkce.exchange(f.ctx, code)
	p := Scope{Home: f.root}
	var tools []Response
	if e == nil {
		// Verify the fresh credential before making it visible on disk. Never
		// discard the previous login on a cancelled or unverified replacement.
		ctx, cancel := context.WithTimeout(f.ctx, 30*time.Second)
		defer cancel()
		srv := mcp.Server{Name: f.name, HasURL: true, URL: f.pkce.resource, Strict: true, Headers: map[string]string{"Authorization": "Bearer " + txt(tokens["access_token"])}}
		session, err := mcp.Connect(ctx, srv, func(string) string { return "" })
		if err != nil {
			e = errors.New("MCP OAuth connection verification failed")
		} else {
			tools = toolRows(session, false)
			session.Close()
		}
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if !f.active() || f.ctx.Err() != nil {
		return
	}
	if e != nil {
		f.end(e.Error())
		return
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	st, err := p.load()
	if err != nil || !p.Allowed() {
		f.end("MCP profile is no longer available")
		return
	}
	x, err := st.entry(f.name, true)
	if err != nil || pyval.JSONDumps(x) != f.entry || mcp.Interpolate(st.server(f.name, x), p.env()).URL != f.pkce.resource {
		f.end("MCP server changed during OAuth")
		return
	}
	store := p.storage(f.name)
	dir := filepath.Dir(store.TokensPath())
	if info, e := os.Lstat(dir); (!os.IsNotExist(e) && (e != nil || !info.IsDir())) || !fileOK(store.TokensPath()) {
		f.end("invalid MCP token store")
		return
	}
	old, readErr := os.ReadFile(store.TokensPath())
	if readErr != nil && !os.IsNotExist(readErr) {
		f.end("failed to read MCP token store")
		return
	}
	store.BoundIssuer = f.pkce.issuer
	if store.WriteTokens(tokens) != nil {
		f.end("failed to save MCP token")
		return
	}
	if x.M["auth"] != "oauth" {
		x.Set("auth", "oauth")
		if st.save() != nil {
			if readErr == nil {
				_ = os.WriteFile(store.TokensPath(), old, 0600)
			} else {
				_ = os.Remove(store.TokensPath())
			}
			f.end("failed to save MCP server")
			return
		}
	}
	f.tools = tools
	f.end("")
	f.pkce.secret = ""
	f.pkce.verifier = ""
}
