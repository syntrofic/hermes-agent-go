package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("mcp add", cmdMcpAdd)
	Register("mcp remove", cmdMcpRemove)
	Register("mcp configure", cmdMcpConfigure)
}

func mcpInfo(w io.Writer, text string)    { fmt.Fprintf(w, "  %s\n", text) }
func mcpSuccess(w io.Writer, text string) { fmt.Fprintf(w, "  ✓ %s\n", text) }
func mcpWarning(w io.Writer, text string) { fmt.Fprintf(w, "  ⚠ %s\n", text) }
func mcpError(w io.Writer, text string)   { fmt.Fprintf(w, "  ✗ %s\n", text) }

type lineReader struct{ *bufio.Reader }

func ensureLines(c *Ctx) *lineReader {
	if lr, ok := c.Stdin.(*lineReader); ok {
		return lr
	}
	lr := &lineReader{bufio.NewReader(c.Stdin)}
	c.Stdin = lr
	return lr
}

func mcpConfirm(c *Ctx, question string, defaultYes bool) bool {
	hint := "Y/n"
	if !defaultYes {
		hint = "y/N"
	}
	fmt.Fprintf(c.Stdout, "  %s [%s]: ", question, hint)
	line, err := ensureLines(c).ReadString('\n')
	if err != nil && len(line) == 0 {
		fmt.Fprintln(c.Stdout)
		return defaultYes
	}
	val := strings.ToLower(strings.TrimSpace(strings.TrimRight(line, "\r\n")))
	if val == "" {
		return defaultYes
	}
	return val == "y" || val == "yes"
}

func readLine(c *Ctx) (string, error) {
	line, err := ensureLines(c).ReadString('\n')
	if err != nil && len(line) == 0 {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func stdinIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func parseEnvAssignments(pairs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range pairs {
		if p == "" {
			continue
		}
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid --env %q (want KEY=VALUE)", p)
		}
		out[k] = v
	}
	return out, nil
}

func cmdMcpAdd(c *Ctx) int {
	name := strArg(c, "name")
	url := strArg(c, "url")
	command := strArg(c, "mcp_command")
	authType := strArg(c, "auth")
	var cmdArgs []string
	if v, ok := c.Args["args"].([]string); ok {
		cmdArgs = v
	} else if v, ok := c.Args["args"].([]any); ok {
		for _, a := range v {
			cmdArgs = append(cmdArgs, fmt.Sprint(a))
		}
	}
	if len(cmdArgs) > 0 && cmdArgs[0] == "--" {
		cmdArgs = cmdArgs[1:]
	}
	var envPairs []string
	if v, ok := c.Args["env"].([]string); ok {
		envPairs = v
	}
	explicitEnv, err := parseEnvAssignments(envPairs)
	if err != nil {
		mcpError(c.Stdout, err.Error())
		return 0
	}
	var connectTimeout any
	if v, ok := c.Args["connect_timeout"]; ok && v != nil {
		connectTimeout = v
	}

	if url != "" && len(explicitEnv) > 0 {
		mcpError(c.Stdout, "--env is only supported for stdio MCP servers (--command or stdio presets)")
		return 0
	}
	if url == "" && command == "" {
		mcpError(c.Stdout, "Must specify --url <endpoint>, --command <cmd>, or --preset <name>")
		mcpInfo(c.Stdout, "Examples:")
		mcpInfo(c.Stdout, `  hermes mcp add ink --url "https://mcp.ml.ink/mcp"`)
		mcpInfo(c.Stdout, `  hermes mcp add github --command npx --args @modelcontextprotocol/server-github`)
		mcpInfo(c.Stdout, `  hermes mcp add myserver --preset mypreset`)
		return 0
	}
	if preset := strArg(c, "preset"); preset != "" && url == "" && command == "" {
		mcpError(c.Stdout, fmt.Sprintf("Unknown MCP preset: %s", preset))
		return 0
	}

	_, servers, err := mcp.LoadMCPServersMap()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if _, exists := mcp.LookupServer(servers, name); exists {
		if !mcpConfirm(c, fmt.Sprintf("Server '%s' already exists. Overwrite?", name), false) {
			mcpInfo(c.Stdout, "Cancelled.")
			return 0
		}
	}

	entry := mcp.NewServerEntry(url, command, cmdArgs, explicitEnv, connectTimeout, nil)
	issues := mcp.ValidateOrWarnIssues(name, entry)
	for _, issue := range issues {
		mcpWarning(c.Stdout, issue)
	}
	if len(issues) > 0 {
		mcpWarning(c.Stdout, fmt.Sprintf("Server '%s' was NOT saved due to suspicious configuration.", name))
		return 0
	}

	if url != "" {
		fmt.Fprintln(c.Stdout)
		mcpInfo(c.Stdout, fmt.Sprintf("Connecting to %s", url))
		needsAuth := mcpConfirm(c, "Does this server require authentication?", true)
		if needsAuth && (authType == "header" || authType == "") {
			// Non-interactive / empty token: continue without headers (matches empty prompt).
			fmt.Fprintf(c.Stdout, "  API key / Bearer token: ")
			tok, _ := readLine(c)
			tok = strings.TrimSpace(tok)
			if strings.HasPrefix(strings.ToLower(tok), "bearer ") {
				tok = strings.TrimSpace(tok[7:])
			}
			if tok != "" {
				hdrs := pyval.NewMap()
				hdrs.Set("Authorization", "Bearer "+tok)
				entry.Set("headers", hdrs)
			}
		}
	}

	fmt.Fprintln(c.Stdout)
	fmt.Fprintf(c.Stdout, "  Connecting to '%s'...\n", name)
	srv := mcp.ServerFromEntry(name, entry)
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeoutDuration(entry, 45*time.Second))
	defer cancel()
	sess, err := mcp.Connect(ctx, srv, os.Getenv)
	if err != nil {
		mcpError(c.Stdout, fmt.Sprintf("Failed to connect: %s", mcp.SanitizeError(err.Error())))
		mcpInfo(c.Stdout, mcpProbeFailureNextStep(name, err))
		if mcpConfirm(c, "Save config anyway (you can test later)?", false) {
			entry.Set("enabled", false)
			if ok, iss := mcp.SaveMCPServer(name, entry); ok {
				mcpSuccess(c.Stdout, fmt.Sprintf("Saved '%s' to config (disabled)", name))
				mcpInfo(c.Stdout, "Fix the issue, then: hermes mcp test "+name)
			} else {
				for _, i := range iss {
					mcpWarning(c.Stdout, i)
				}
			}
		}
		return 0
	}
	defer sess.Close()

	tools := sess.Tools
	if len(tools) == 0 {
		mcpWarning(c.Stdout, "Server connected but reported no tools.")
		if mcpConfirm(c, "Save config anyway?", true) {
			if ok, iss := mcp.SaveMCPServer(name, entry); ok {
				mcpSuccess(c.Stdout, fmt.Sprintf("Saved '%s' to config", name))
			} else {
				for _, i := range iss {
					mcpWarning(c.Stdout, i)
				}
			}
		}
		return 0
	}

	count, cancelled := mcpChooseTools(c, name, tools, entry)
	if cancelled {
		return 0
	}
	entry.Set("enabled", true)
	ok, iss := mcp.SaveMCPServer(name, entry)
	if !ok {
		for _, i := range iss {
			mcpWarning(c.Stdout, i)
		}
		return 0
	}
	fmt.Fprintln(c.Stdout)
	mcpSuccess(c.Stdout, fmt.Sprintf("Saved '%s' to %s/config.yaml (%d/%d tools enabled)",
		name, mcp.DisplayHermesHome(), count, len(tools)))
	mcpInfo(c.Stdout, "Start a new session to use these tools, or run /reload mcp to load them into open sessions.")
	return 0
}

func mcpProbeFailureNextStep(name string, err error) string {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "missing executable") {
		return fmt.Sprintf("Install that command, or set mcp_servers.%s.command in %s/config.yaml to its full path.", name, mcp.DisplayHermesHome())
	}
	return fmt.Sprintf("Check the server is running and the URL/command in its config, then run: hermes mcp test %s", name)
}

func connectTimeoutDuration(entry *pyval.Map, fallback time.Duration) time.Duration {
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

func mcpChooseTools(c *Ctx, name string, tools []mcp.Tool, entry *pyval.Map) (count int, cancelled bool) {
	fmt.Fprintln(c.Stdout)
	mcpSuccess(c.Stdout, fmt.Sprintf("Connected! Found %d tool(s) from '%s':", len(tools), name))
	fmt.Fprintln(c.Stdout)
	for _, t := range tools {
		desc := t.Description
		if len(desc) > 60 {
			desc = desc[:60] + "..."
		}
		fmt.Fprintf(c.Stdout, "    %-40s %s\n", t.Name, desc)
	}
	fmt.Fprintln(c.Stdout)
	fmt.Fprintf(c.Stdout, "  Enable all %d tools? [Y/n/select]: ", len(tools))
	line, err := readLine(c)
	if err != nil {
		fmt.Fprintln(c.Stdout)
		mcpInfo(c.Stdout, "Cancelled.")
		return 0, true
	}
	choice := strings.ToLower(strings.TrimSpace(line))
	if choice == "n" || choice == "no" {
		mcpInfo(c.Stdout, "Cancelled — server not saved.")
		return 0, true
	}
	if choice == "s" || choice == "select" {
		// Numbered multi-select (curses checklist not ported).
		fmt.Fprintf(c.Stdout, "  Enter tool numbers (comma-separated) or 'all': ")
		sel, err := readLine(c)
		if err != nil || strings.TrimSpace(sel) == "" {
			mcpInfo(c.Stdout, "No tools selected — server not saved.")
			return 0, true
		}
		sel = strings.TrimSpace(sel)
		if strings.EqualFold(sel, "all") {
			return len(tools), false
		}
		var names []string
		for _, part := range strings.Split(sel, ",") {
			part = strings.TrimSpace(part)
			var idx int
			if _, err := fmt.Sscanf(part, "%d", &idx); err != nil || idx < 1 || idx > len(tools) {
				continue
			}
			names = append(names, tools[idx-1].Name)
		}
		if len(names) == 0 {
			mcpInfo(c.Stdout, "No tools selected — server not saved.")
			return 0, true
		}
		mcp.SetToolsInclude(entry, names)
		return len(names), false
	}
	return len(tools), false
}

func cmdMcpRemove(c *Ctx) int {
	name := strArg(c, "name")
	_, servers, err := mcp.LoadMCPServersMap()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if _, ok := mcp.LookupServer(servers, name); !ok {
		mcpError(c.Stdout, fmt.Sprintf("Server '%s' not found in config.", name))
		if names := mcp.ServerNames(servers); len(names) > 0 {
			mcpInfo(c.Stdout, "Available servers: "+strings.Join(names, ", "))
		}
		return 0
	}
	if !mcpConfirm(c, fmt.Sprintf("Remove server '%s'?", name), true) {
		mcpInfo(c.Stdout, "Cancelled.")
		return 0
	}
	ok, err := mcp.RemoveMCPServer(name)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if ok {
		mcpSuccess(c.Stdout, fmt.Sprintf("Removed '%s' from config", name))
		// Official always prints this when MCPOAuthManager.remove does not raise.
		mcpSuccess(c.Stdout, "Cleaned up OAuth tokens")
	}
	return 0
}

func cmdMcpConfigure(c *Ctx) int {
	if !stdinIsTerminal(c.Stdin) {
		fmt.Fprintln(c.Stderr, "Error: 'hermes mcp configure' requires an interactive terminal.")
		return 1
	}
	name := strArg(c, "name")
	_, servers, err := mcp.LoadMCPServersMap()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	entry, ok := mcp.LookupServer(servers, name)
	if !ok {
		mcpError(c.Stdout, fmt.Sprintf("Server '%s' not found in config.", name))
		if names := mcp.ServerNames(servers); len(names) > 0 {
			mcpInfo(c.Stdout, "Available: "+strings.Join(names, ", "))
		}
		return 0
	}
	fmt.Fprintln(c.Stdout)
	fmt.Fprintf(c.Stdout, "  Connecting to '%s' to discover tools...\n", name)
	srv := mcp.ServerFromEntry(name, entry)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	sess, err := mcp.Connect(ctx, srv, os.Getenv)
	if err != nil {
		mcpError(c.Stdout, fmt.Sprintf("Failed to connect: %s", mcp.SanitizeError(err.Error())))
		return 0
	}
	defer sess.Close()
	all := sess.Tools
	if len(all) == 0 {
		mcpWarning(c.Stdout, "Server reports no tools.")
		return 0
	}
	s := mcp.ServerFromEntry(name, entry)
	include, exclude, includePresent := mcp.ToolFilters(s)
	pre := map[int]bool{}
	if includePresent {
		set := map[string]bool{}
		for _, n := range include {
			set[n] = true
		}
		for i, t := range all {
			if set[t.Name] {
				pre[i] = true
			}
		}
	} else if len(exclude) > 0 {
		set := map[string]bool{}
		for _, n := range exclude {
			set[n] = true
		}
		for i, t := range all {
			if !set[t.Name] {
				pre[i] = true
			}
		}
	} else {
		for i := range all {
			pre[i] = true
		}
	}
	mcpInfo(c.Stdout, fmt.Sprintf("Currently %d/%d tools enabled for '%s'.", len(pre), len(all), name))
	fmt.Fprintln(c.Stdout)
	for i, t := range all {
		mark := " "
		if pre[i] {
			mark = "*"
		}
		desc := t.Description
		if len(desc) > 55 {
			desc = desc[:55] + "..."
		}
		fmt.Fprintf(c.Stdout, "  %s %2d) %-36s %s\n", mark, i+1, t.Name, desc)
	}
	fmt.Fprintf(c.Stdout, "  Enter numbers to enable (comma-separated), 'all', or empty to cancel: ")
	line, err := readLine(c)
	if err != nil || strings.TrimSpace(line) == "" {
		mcpInfo(c.Stdout, "No changes made.")
		return 0
	}
	line = strings.TrimSpace(line)
	chosen := map[int]bool{}
	if strings.EqualFold(line, "all") {
		for i := range all {
			chosen[i] = true
		}
	} else {
		for _, part := range strings.Split(line, ",") {
			part = strings.TrimSpace(part)
			var idx int
			if _, err := fmt.Sscanf(part, "%d", &idx); err != nil || idx < 1 || idx > len(all) {
				continue
			}
			chosen[idx-1] = true
		}
	}
	same := len(chosen) == len(pre)
	if same {
		for i := range chosen {
			if !pre[i] {
				same = false
				break
			}
		}
	}
	if same {
		mcpInfo(c.Stdout, "No changes made.")
		return 0
	}
	excludeMode := len(exclude) > 0 && !includePresent
	if len(chosen) == len(all) && !excludeMode {
		mcp.ClearTools(entry)
	} else {
		var names []string
		for i := range all {
			if chosen[i] {
				names = append(names, all[i].Name)
			}
		}
		mcp.SetToolsInclude(entry, names)
	}
	if ok, iss := mcp.SaveMCPServer(name, entry); !ok {
		for _, i := range iss {
			mcpWarning(c.Stdout, i)
		}
		return 0
	}
	mcpSuccess(c.Stdout, fmt.Sprintf("Updated config: %d/%d tools enabled", len(chosen), len(all)))
	mcpInfo(c.Stdout, "Run /reload mcp for changes to take effect.")
	return 0
}
