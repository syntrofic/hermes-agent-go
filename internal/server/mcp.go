package server

import (
	"context"
	"crypto/sha1"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/mcpadmin"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var catalogSlug = regexp.MustCompile("[^a-z0-9]+")

func installAction(name string) string {
	slug := strings.Trim(catalogSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(slug) > 48 {
		slug = slug[:48]
	}
	if slug == "" {
		slug = "server"
	}
	return fmt.Sprintf("mcp-install-%s-%x", slug, sha1.Sum([]byte(name)))[:len("mcp-install-")+len(slug)+9]
}

// A dashboard account or forwarded browser session must not be able to add
// executables to the host. Require a local listener, direct peer and token.
// The browser redirect has no dashboard token; the original state is required.
func (s *Server) allowMCP(w http.ResponseWriter, r *http.Request, callback bool) bool {
	return s.allowLocalAdmin(w, r, "MCP", callback)
}
func (s *Server) allowLocalAdmin(w http.ResponseWriter, r *http.Request, service string, callback bool) bool {
	if !callback && !s.requireToken(w, r) {
		return false
	}
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	host := hostHeaderHostname(r.Host)
	deny := s.authRequired || s.host != "" && !IsLoopbackHost(s.host) || err != nil || !net.ParseIP(peer).IsLoopback() || !IsLoopbackHost(host)
	for _, key := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-IP"} {
		if r.Header.Get(key) != "" {
			deny = true
		}
	}
	if origin := r.Header.Get("Origin"); origin != "" && !callback {
		parsed, e := url.Parse(origin)
		if e != nil || parsed.Scheme != "http" || parsed.User != nil || !strings.EqualFold(parsed.Host, r.Host) {
			deny = true
		}
	}
	if s.Addr() != "" {
		_, actual, _ := net.SplitHostPort(s.Addr())
		_, port, e := net.SplitHostPort(r.Host)
		if e != nil || actual != port {
			deny = true
		}
	}
	if deny {
		writeJSON(w, 403, map[string]string{"detail": service + " administration requires a local operator"})
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}
func (s *Server) registerMCP(mux *http.ServeMux) {
	flows := &mcpadmin.Flows{}
	if s.serveCtx != nil {
		context.AfterFunc(s.serveCtx, flows.Close)
	}
	mux.HandleFunc("GET /api/mcp/oauth/callback/{server_name...}", func(w http.ResponseWriter, r *http.Request) {
		if s.allowMCP(w, r, true) {
			flows.Callback(w, r.PathValue("server_name"), "", r.URL.Query())
		}
	})
	for pattern, op := range map[string]string{
		"GET /api/mcp/catalog": "catalog", "POST /api/mcp/catalog/install": "install",
		"GET /api/mcp/servers": "list", "POST /api/mcp/servers": "add", "PUT /api/mcp/servers": "replace",
		"DELETE /api/mcp/servers/{name}": "remove", "POST /api/mcp/servers/{name}/test": "test",
		"POST /api/mcp/servers/{name}/auth": "auth", "PUT /api/mcp/servers/{name}/enabled": "enabled",
		"GET /api/mcp/oauth/flows/{flow_id}": "poll", "DELETE /api/mcp/oauth/flows/{flow_id}": "cancel",
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !s.allowMCP(w, r, false) {
				return
			}
			reply := func(out mcpadmin.Response, err *mcpadmin.Failure) {
				if err != nil {
					writeJSON(w, err.HTTP, map[string]string{"detail": err.Message})
					return
				}
				writeJSON(w, 200, out)
			}
			if op == "poll" || op == "cancel" {
				reply(flows.HTTPFlow(r.PathValue("flow_id"), op == "cancel"))
				return
			}
			name := r.PathValue("name")
			body := pyval.NewMap()
			switch op {
			case "add", "replace", "install", "enabled":
				var ok bool
				body, ok = dashboardRequest(w, r)
				if !ok {
					return
				}
				if op == "add" || op == "install" {
					name, ok = dashboardString(w, body, "name")
					if !ok {
						return
					}
					name = strings.TrimSpace(name)
				}
				if op == "enabled" {
					if _, ok := body.M["enabled"].(bool); !ok {
						invalidDashboardField(w, "enabled", "bool_type", "Input should be a valid boolean")
						return
					}
				}
				if op == "replace" {
					if _, ok := body.M["servers"].(*pyval.Map); !ok {
						invalidDashboardField(w, "servers", "dict_type", "Input should be a valid dictionary")
						return
					}
				}
			}
			scope, ok := dashboardRequestScope(w, r, body)
			if !ok {
				return
			}
			p := mcpadmin.Scope{Home: scope.Home, Dashboard: true}
			switch op {
			case "list":
				reply(p.List(false))
			case "catalog":
				reply(p.Catalog())
			case "auth":
				redirect := "http://" + r.Host + "/api/mcp/oauth/callback/" + url.PathEscape(name)
				reply(flows.Start(r.Context(), p, name, redirect))
			case "test":
				reply(p.Probe(r.Context(), name))
			case "install":
				dashboardConfigLock.Lock()
				defer dashboardConfigLock.Unlock()
				reply(p.Install(body, func(name string) (string, error) {
					action := installAction(name)
					_, e := s.gatewayActions.spawn("action-"+action, []string{"-p", scope.Name, "mcp", "install", name})
					return action, e
				}))
			default:
				dashboardConfigLock.Lock()
				defer dashboardConfigLock.Unlock()
				reply(p.Mutate(op, name, body))
			}
		})
	}
}
