package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

func init() {
	Register("mcp test", cmdMcpTest)
}

func mcpTestInfo(w io.Writer, text string)    { fmt.Fprintf(w, "  %s\n", text) }
func mcpTestSuccess(w io.Writer, text string) { fmt.Fprintf(w, "  ✓ %s\n", text) }
func mcpTestError(w io.Writer, text string)   { fmt.Fprintf(w, "  ✗ %s\n", text) }

var (
	mcpEnvVarPattern      = regexp.MustCompile(`\$\{[^}]+\}`)
	mcpAuthSchemePrefixRe = regexp.MustCompile(`(?i)^(?:Bearer|Basic|Token|Digest)\s+`)
)

func redactMcpHeaderDisplay(_ string, value string) string {
	if value != "" && headerValueIsOnlyEnvRefs(value) {
		return value
	}
	return "***"
}

func headerValueIsOnlyEnvRefs(value string) bool {
	leftover := mcpEnvVarPattern.ReplaceAllString(value, "")
	leftover = mcpAuthSchemePrefixRe.ReplaceAllString(leftover, "")
	return strings.Trim(leftover, " \t;,") == ""
}

func mcpTestProbeNextStep(name string, err error) string {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "401") || strings.Contains(msg, "403") ||
		strings.Contains(msg, "unauthorized") || strings.Contains(msg, "authentication") {
		return fmt.Sprintf("The server rejected the sign-in. Run: hermes mcp login %s", name)
	}
	if strings.Contains(msg, "missing executable") {
		return fmt.Sprintf("Install that command, or set mcp_servers.%s.command in %s/config.yaml to its full path.",
			name, home.Display())
	}
	return fmt.Sprintf("Check the server is running and the URL/command in its config, then run: hermes mcp test %s", name)
}

func mcpTestPrintTools(w io.Writer, tools []mcp.Tool) {
	const width, descMax = 36, 55
	for _, t := range tools {
		desc := t.Description
		if len(desc) > descMax {
			desc = desc[:descMax] + "..."
		}
		fmt.Fprintf(w, "    %-*s %s\n", width, t.Name, desc)
	}
}

// lookupMCPServer returns the named server, its raw entry, the full mcp_servers map, and found.
func lookupMCPServer(name string) (srv mcp.Server, entry *pyval.Map, all *pyval.Map, found bool, err error) {
	user, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return mcp.Server{}, nil, nil, false, err
	}
	if user == nil {
		return mcp.Server{}, nil, nil, false, nil
	}
	raw, ok := user.Get("mcp_servers")
	if !ok || raw == nil {
		return mcp.Server{}, nil, nil, false, nil
	}
	m, ok := raw.(*pyval.Map)
	if !ok || m == nil {
		return mcp.Server{}, nil, nil, false, nil
	}
	v, ok := m.Get(name)
	if !ok || v == nil {
		return mcp.Server{}, nil, m, false, nil
	}
	cm, ok := v.(*pyval.Map)
	if !ok || cm == nil {
		return mcp.Server{}, nil, m, false, nil
	}
	for _, s := range mcp.ServersFromUserConfig(user) {
		if s.Name == name {
			return s, cm, m, true, nil
		}
	}
	return mcp.Server{}, cm, m, false, nil
}

func connectTimeoutFromEntry(entry *pyval.Map, fallback time.Duration) time.Duration {
	if entry == nil {
		return fallback
	}
	v, ok := entry.Get("connect_timeout")
	if !ok || v == nil {
		return fallback
	}
	switch t := v.(type) {
	case float64:
		return time.Duration(t * float64(time.Second))
	case int:
		return time.Duration(t) * time.Second
	case int64:
		return time.Duration(t) * time.Second
	default:
		return fallback
	}
}

func cmdMcpTest(c *Ctx) int {
	name := strArg(c, "name")
	srv, entry, all, found, err := lookupMCPServer(name)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if !found {
		mcpTestError(c.Stdout, fmt.Sprintf("Server '%s' not found in config.", name))
		if all != nil && len(all.Keys) > 0 {
			mcpTestInfo(c.Stdout, "Available: "+strings.Join(append([]string(nil), all.Keys...), ", "))
		}
		return 3
	}

	fmt.Fprintln(c.Stdout)
	fmt.Fprintf(c.Stdout, "  Testing '%s'...\n", name)
	if srv.HasURL {
		shown := redact.SensitiveText(srv.URL, redact.Options{Force: true, RedactURLCredentials: true})
		mcpTestInfo(c.Stdout, "Transport: HTTP → "+shown)
	} else {
		cmd := srv.Command
		if cmd == "" {
			cmd = "?"
		}
		mcpTestInfo(c.Stdout, "Transport: stdio → "+cmd)
	}

	auth := ""
	if v, ok := entry.Get("auth"); ok && v != nil {
		auth = fmt.Sprint(v)
	}
	if auth == "oauth" {
		mcpTestInfo(c.Stdout, "Auth: OAuth 2.0")
	} else if len(srv.Headers) > 0 {
		keys := make([]string, 0, len(srv.Headers))
		for k := range srv.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			kl := strings.ToLower(k)
			if strings.Contains(kl, "key") || strings.Contains(kl, "auth") {
				fmt.Fprintf(c.Stdout, "    %s: %s\n", k, redactMcpHeaderDisplay(k, srv.Headers[k]))
			}
		}
	} else {
		mcpTestInfo(c.Stdout, "Auth: none")
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeoutFromEntry(entry, 30*time.Second))
	defer cancel()
	sess, err := mcp.Connect(ctx, srv, os.Getenv)
	elapsed := time.Since(start)
	if err != nil {
		mcpTestError(c.Stdout, fmt.Sprintf("Connection failed (%.1fs): %s", elapsed.Seconds(), mcp.SanitizeError(err.Error())))
		mcpTestInfo(c.Stdout, mcpTestProbeNextStep(name, err))
		return 1
	}
	defer sess.Close()

	tools := sess.Tools
	mcpTestSuccess(c.Stdout, fmt.Sprintf("Connected (%.0fms)", float64(elapsed.Milliseconds())))
	mcpTestSuccess(c.Stdout, fmt.Sprintf("Tools discovered: %d", len(tools)))
	if len(tools) > 0 {
		fmt.Fprintln(c.Stdout)
		mcpTestPrintTools(c.Stdout, tools)
	}
	fmt.Fprintln(c.Stdout)
	return 0
}
