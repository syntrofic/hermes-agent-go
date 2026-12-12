package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/mcpadmin"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("mcp login", cmdMcpLogin)
	Register("mcp reauth", cmdMcpReauth)
}

func mcpLoginInfo(w io.Writer, text string)    { fmt.Fprintf(w, "  %s\n", text) }
func mcpLoginSuccess(w io.Writer, text string) { fmt.Fprintf(w, "  ✓ %s\n", text) }
func mcpLoginError(w io.Writer, text string)   { fmt.Fprintf(w, "  ✗ %s\n", text) }

func mcpPrinter(c *Ctx) mcp.ReauthPrinter {
	return mcp.ReauthPrinter{Out: c.Stdout, ErrOut: c.Stderr, Browser: func(ctx context.Context, name string) ([]mcp.Tool, error) {
		p := mcpadmin.Scope{Home: home.Dir()}
		return p.BrowserLogin(ctx, name, func(link string) {
			fmt.Fprintf(c.Stderr, "Open this URL to authorize MCP access:\n%s\n", link)
			if os.Getenv("SSH_TTY") != "" || os.Getenv("SSH_CONNECTION") != "" {
				return
			}
			if runtime.GOOS == "darwin" && os.Getenv("BROWSER") == "" {
				cmd := exec.CommandContext(ctx, "/usr/bin/open", link)
				if cmd.Start() == nil {
					go cmd.Wait()
				}
				return
			}
			openBrowser(link)
		})
	}}
}

func loadMCPServersForLogin(c *Ctx) (*pyval.Map, int) {
	_, servers, err := mcp.LoadMCPServersMap()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return nil, 1
	}
	return servers, 0
}

func lookupMCPLoginServer(c *Ctx, name string, servers *pyval.Map) *pyval.Map {
	entry, ok := mcp.LookupServer(servers, name)
	if ok {
		return entry
	}
	mcpLoginError(c.Stdout, fmt.Sprintf("Server '%s' not found in config.", name))
	names := mcp.ServerNames(servers)
	if len(names) > 0 {
		mcpLoginInfo(c.Stdout, "Available servers: "+strings.Join(names, ", "))
	}
	return nil
}

func cmdMcpLogin(c *Ctx) int {
	name := strArg(c, "name")
	flow := strArg(c, "flow")
	servers, code := loadMCPServersForLogin(c)
	if code != 0 {
		return code
	}
	entry := lookupMCPLoginServer(c, name, servers)
	if entry != nil {
		mcp.ReauthOAuthServer(name, entry, flow, mcpPrinter(c))
	}
	return 0
}

func cmdMcpReauth(c *Ctx) int {
	servers, code := loadMCPServersForLogin(c)
	if code != 0 {
		return code
	}
	all := boolArg(c, "all")
	name := strArg(c, "name")
	if all {
		type pair struct {
			name  string
			entry *pyval.Map
		}
		var oauthServers []pair
		for _, n := range mcp.ServerNames(servers) {
			e, ok := mcp.LookupServer(servers, n)
			if !ok {
				continue
			}
			if entryStrAuth(e) == "oauth" && entryStrURL(e) != "" {
				oauthServers = append(oauthServers, pair{n, e})
			}
		}
		if len(oauthServers) == 0 {
			mcpLoginInfo(c.Stdout, "No OAuth-based MCP servers found in config.")
			return 0
		}
		fmt.Fprintln(c.Stdout)
		mcpLoginInfo(c.Stdout, fmt.Sprintf("Re-authenticating %d OAuth server(s) one at a time...", len(oauthServers)))
		succeeded := 0
		for _, s := range oauthServers {
			fmt.Fprintln(c.Stdout)
			fmt.Fprintf(c.Stdout, "  ── %s ──\n", s.name)
			if mcp.ReauthOAuthServer(s.name, s.entry, "", mcpPrinter(c)) {
				succeeded++
			}
		}
		fmt.Fprintln(c.Stdout)
		mcpLoginSuccess(c.Stdout, fmt.Sprintf("Re-authenticated %d/%d server(s)", succeeded, len(oauthServers)))
		return 0
	}
	if name == "" {
		mcpLoginError(c.Stdout, "Specify a server name, or use --all to re-auth every OAuth server.")
		mcpLoginInfo(c.Stdout, "Usage: hermes mcp reauth <name>   |   hermes mcp reauth --all")
		return 0
	}
	entry := lookupMCPLoginServer(c, name, servers)
	if entry != nil {
		mcp.ReauthOAuthServer(name, entry, "", mcpPrinter(c))
	}
	return 0
}

func entryStrAuth(e *pyval.Map) string {
	v, ok := e.Get("auth")
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func entryStrURL(e *pyval.Map) string {
	v, ok := e.Get("url")
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}
