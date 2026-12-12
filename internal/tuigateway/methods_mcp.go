package tuigateway

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcpadmin"
)

func init() {
	Register("mcp.catalog", mcpHandler("catalog"))
	Register("reload.mcp", mcpHandler("reload"))
	for _, op := range []string{"list", "status", "add", "set_api_key", "test", "remove", "oauth.start", "oauth.poll", "oauth.cancel", "oauth.callback"} {
		Register("mcp.servers."+op, mcpHandler(op))
	}
}

func (c Conn) bindMCP(opts *agent.OneshotOpts, dir string) {
	if c.transport == nil || !c.LocalOperator || c.OwnerCapabilities != nil {
		return
	}
	if dir == "" {
		dir = home.Dir()
	}
	scope := mcpadmin.Scope{Home: dir, Pool: &c.transport.mcpPool}
	opts.OpenMCP = scope.OpenTurn
}

func mcpHandler(op string) Handler {
	return func(c Conn, id any, p map[string]any) any {
		param := func(k string) string { return strings.TrimSpace(strOrEmpty(p[k])) }
		name, sid, profile := param("name"), param("session_id"), param("profile")
		read := op == "catalog" || op == "list" || op == "status"
		if !read && op != "reload" && name == "" {
			return Err(id, 4063, "name required")
		}
		if op == "set_api_key" && strOrEmpty(p["value"]) == "" {
			return Err(id, 4063, "value required")
		}
		if strings.HasPrefix(op, "oauth.") && op != "oauth.start" && sid == "" {
			return Err(id, 4063, "session_id required")
		}
		if profile == "current" {
			profile = ""
		}
		dir, ok := projectHome(profile)
		if !ok {
			return Err(id, 4064, "profile '"+profile+"' not found")
		}
		ctx := context.Background()
		scope := mcpadmin.Scope{Home: dir}
		flows := &mcpadmin.Flows{}
		if c.transport != nil {
			ctx = c.transport.ctx
			scope.Pool = &c.transport.mcpPool
			flows = &c.transport.mcpFlows
		} else {
			defer flows.Close()
		}
		if op == "reload" && !truthy(p["confirm"]) && scope.NeedsConfirmation() {
			return OK(id, map[string]any{"status": "confirm_required", "message": mcpadmin.ConfirmMessage})
		}
		if c.OwnerCapabilities != nil || !c.LocalOperator && (!read || filepath.Clean(dir) != filepath.Clean(home.Dir())) {
			return refused(id, "permission_denied", "")
		}
		var result mcpadmin.Response
		var failure *mcpadmin.Failure
		switch op {
		case "list", "status":
			result, failure = scope.List(op == "status")
		case "catalog":
			result, failure = scope.Catalog()
		case "test":
			result, failure = scope.Probe(ctx, name)
		case "oauth.start":
			if c.transport == nil {
				return Err(id, 5024, "OAuth requires a live connection")
			}
			result, failure = flows.Start(ctx, scope, name, param("client_redirect_uri"))
		case "oauth.poll", "oauth.cancel", "oauth.callback":
			result = flows.RPC(scope, op, name, sid, p)
		case "reload":
			cwd := ""
			liveMu.Lock()
			if s := liveByRuntime[sid]; s != nil {
				cwd = s.CWD
				if s.ProfileHome != "" {
					scope.Home = s.ProfileHome
				}
			}
			liveMu.Unlock()
			result, failure = scope.Reload(ctx, cwd, param("rev"), truthy(p["always"]))
		default:
			result, failure = scope.Mutate(op, name, mcpadmin.FromMap(p))
		}
		if failure != nil {
			return Err(id, failure.RPC, failure.Message)
		}
		return OK(id, result)
	}
}
