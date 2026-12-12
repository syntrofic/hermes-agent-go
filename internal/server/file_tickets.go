package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type fileGrant struct {
	target, scope       string
	file, owner, base   os.FileInfo
	ownerPath, basePath string
	remaining           int
	expires             time.Time
	generation          [32]byte
}
type downloadTickets struct {
	mu     sync.Mutex
	issued map[string]fileGrant
}

func (s *Server) registerManaged(mux *http.ServeMux) {
	for _, route := range []string{"GET /api/files", "GET /api/files/read", "GET /api/files/download", "GET /api/files/stream", "HEAD /api/files/stream", "POST /api/files/ticket", "POST /api/files/upload", "POST /api/files/upload-stream", "POST /api/files/mkdir", "DELETE /api/files"} {
		mux.HandleFunc(route, s.handleManaged)
	}
}

func (s *Server) handleManaged(w http.ResponseWriter, r *http.Request) {
	if s.redeemFile(w, r) {
		return
	}
	if !s.requireToken(w, r) {
		return
	}
	if s.authRequired || s.host != "" && !IsLoopbackHost(s.host) {
		writeFileProblem(w, 403, "Local file access requires a loopback dashboard")
		return
	}
	p, e := getManagedPolicy()
	if e != nil {
		writeFileProblem(w, 403, "Managed files root is not available")
		return
	}
	if r.URL.Path == "/api/files/ticket" {
		s.issueFile(w, r, p)
		return
	}
	if r.Method == http.MethodPost || r.Method == http.MethodDelete {
		p.mutateManaged(w, r)
		return
	}
	path, code, msg := p.target(r.URL.Query().Get("path"), false)
	if code != 0 {
		writeFileProblem(w, code, msg)
		return
	}
	if r.URL.Path == "/api/files" {
		p.listManaged(w, path)
		return
	}
	p.readManaged(w, r, path)
}

func (s *Server) issueFile(w http.ResponseWriter, r *http.Request, policy managedPolicy) {
	var body struct {
		Path    string  `json:"path"`
		Route   string  `json:"route"`
		Profile *string `json:"profile"`
		Session *string `json:"session_id"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	if d.Decode(&body) != nil || d.Decode(new(any)) != io.EOF || strings.TrimSpace(body.Path) == "" || body.Route != "stream" && body.Route != "download" {
		writeFileProblem(w, 422, "Invalid file ticket request")
		return
	}
	q := url.Values{"path": {body.Path}}
	if body.Profile != nil {
		q.Set("profile", *body.Profile)
	}
	if body.Session != nil {
		q.Set("session_id", *body.Session)
	}
	scope, code, issue := resolveDashboardProfile(q.Get("profile"), true)
	if code != 0 {
		writeJSON(w, code, issue)
		return
	}
	owner, e := os.Stat(scope.Home)
	if e != nil {
		writeFileProblem(w, 404, "File ticket profile is unavailable")
		return
	}
	root, e := os.Stat(policy.root)
	if e != nil {
		writeFileProblem(w, 404, "File ticket profile is unavailable")
		return
	}
	ws := newLocalWorkspace(scope.Home)
	if body.Session != nil {
		db, e := store.OpenReadOnly(store.DefaultPath(scope.Home))
		if e != nil {
			writeFileProblem(w, 404, "Session not found")
			return
		}
		row, ok, e := db.LookupSession(*body.Session)
		db.Close()
		if !ok || e != nil {
			writeFileProblem(w, 404, "Session not found")
			return
		}
		ws.session = row.CWD
	}
	now := time.Now()
	route, ttl, uses := "/api/fs/download", time.Minute, 3
	var target string
	if body.Route == "stream" {
		route, ttl, uses = "/api/files/stream", time.Hour, -1
		target, code, msg := policy.target(body.Path, false)
		if code != 0 {
			writeFileProblem(w, code, msg)
			return
		}
		if !isStreamable(target) {
			writeFileProblem(w, 400, "File is not a supported media type")
			return
		}
		s.issuePinnedFile(w, route+"?"+q.Encode(), target, scope.Home, policy.root, owner, root, now, ttl, uses)
		return
	}
	if policy.locked {
		var msg string
		target, code, msg = policy.target(body.Path, false)
		if code != 0 {
			writeFileProblem(w, code, msg)
			return
		}
	} else {
		target, _, e = ws.resolve(body.Path, false)
		if e != nil {
			writeFileProblem(w, 403, e.Error())
			return
		}
	}
	s.issuePinnedFile(w, route+"?"+q.Encode(), target, scope.Home, policy.root, owner, root, now, ttl, uses)
}

func (s *Server) issuePinnedFile(w http.ResponseWriter, scope, target, ownerPath, rootPath string, owner, root os.FileInfo, now time.Time, ttl time.Duration, uses int) {
	f, st, code, msg := managedReader(target)
	if code != 0 {
		writeFileProblem(w, code, msg)
		return
	}
	f.Close()
	var nonce [32]byte
	rand.Read(nonce[:])
	ticket := base64.RawURLEncoding.EncodeToString(nonce[:])
	t := &s.downloads
	t.mu.Lock()
	if t.issued == nil {
		t.issued = make(map[string]fileGrant)
	}
	oldest := ""
	for k, g := range t.issued {
		if !now.Before(g.expires) {
			delete(t.issued, k)
			continue
		}
		if oldest == "" || g.expires.Before(t.issued[oldest].expires) {
			oldest = k
		}
	}
	if len(t.issued) >= 1024 {
		delete(t.issued, oldest)
	}
	t.issued[ticket] = fileGrant{target: target, scope: scope, file: st, owner: owner, ownerPath: ownerPath, base: root, basePath: rootPath, remaining: uses, expires: now.Add(ttl), generation: sha256.Sum256([]byte(s.token))}
	t.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]string{"ticket": ticket})
}

func (s *Server) redeemFile(w http.ResponseWriter, r *http.Request) bool {
	if (r.URL.Path != "/api/files/stream" && r.URL.Path != "/api/fs/download") || !r.URL.Query().Has("ticket") {
		return false
	}
	reject := func() bool { writeFileProblem(w, 401, "Unauthorized"); return true }
	if s.authRequired || s.host != "" && !IsLoopbackHost(s.host) || r.Method != "GET" && r.Method != "HEAD" {
		return reject()
	}
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil || len(q["ticket"]) != 1 || q.Get("ticket") == "" {
		return reject()
	}
	token := q.Get("ticket")
	q.Del("ticket")
	t := &s.downloads
	t.mu.Lock()
	g, ok := t.issued[token]
	if !ok || g.scope != r.URL.Path+"?"+q.Encode() {
		t.mu.Unlock()
		return reject()
	}
	if !time.Now().Before(g.expires) || g.generation != sha256.Sum256([]byte(s.token)) {
		delete(t.issued, token)
		t.mu.Unlock()
		return reject()
	}
	if g.remaining > 0 {
		g.remaining--
		if g.remaining == 0 {
			delete(t.issued, token)
		} else {
			t.issued[token] = g
		}
	}
	t.mu.Unlock()
	for path, old := range map[string]os.FileInfo{g.ownerPath: g.owner, g.basePath: g.base} {
		current, e := os.Stat(path)
		if e != nil || !os.SameFile(old, current) {
			return reject()
		}
	}
	if current, e := getManagedPolicy(); e != nil || current.root != g.basePath || current.locked && !previewPathAllowed(current.root, g.target) {
		return reject()
	}
	if !filepath.IsAbs(g.target) || sensitivePreviewPath(g.target) {
		return reject()
	}
	f, st, code, msg := managedReader(g.target)
	if code != 0 {
		writeFileProblem(w, code, msg)
		return true
	}
	defer f.Close()
	if !os.SameFile(st, g.file) {
		writeFileProblem(w, 403, "File ticket target changed")
		return true
	}
	servePinnedFile(w, r, f, st, g.target, r.URL.Path == "/api/files/stream")
	return true
}
