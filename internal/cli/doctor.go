package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func init() { Register("doctor", cmdDoctor) }

const doctorAdvisory = "shai-hulud-2026-05"

func ackDoctorAdvisory(c *Ctx, id string) int {
	if id != doctorAdvisory {
		fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("Unknown advisory ID: %s. Known IDs: %s", pyval.Repr(id), doctorAdvisory), config.ColorRed))
		return 2
	}
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err == nil {
		security, _ := cfg.M["security"].(*pyval.Map)
		if security == nil {
			security = pyval.NewMap()
			cfg.Set("security", security)
		}
		list, _ := security.M["acked_advisories"].([]any)
		if !slices.Contains(list, any(id)) {
			security.Set("acked_advisories", append(list, id))
			err = config.SaveConfig(home.ConfigPath(), cfg)
		}
	}
	if err != nil {
		fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("  ✗ Could not save the acknowledgement for %s. Make sure %s/config.yaml is writable (`hermes config path` prints the exact file), then re-run `hermes doctor --ack %s`.", id, home.Display(), id), config.ColorRed))
		return 1
	}
	fmt.Fprintln(c.Stdout, config.Color(fmt.Sprintf("  ✓ Acknowledged advisory %s. It will no longer trigger startup banners.", id), config.ColorGreen))
	return 0
}

type doctorReport struct {
	out    io.Writer
	fix    bool
	fixed  int
	issues []string
	manual []string
}

func (d *doctorReport) section(title string) {
	fmt.Fprintln(d.out, "\n"+config.Color("◆ "+title, config.ColorCyan, config.ColorBold))
}
func (d *doctorReport) ok(text string) {
	fmt.Fprintln(d.out, "  "+config.Color("✓", config.ColorGreen)+" "+text)
}
func (d *doctorReport) warn(text string) {
	fmt.Fprintln(d.out, "  "+config.Color("⚠", config.ColorYellow)+" "+text)
}
func (d *doctorReport) info(text string) {
	fmt.Fprintln(d.out, "    "+config.Color("→", config.ColorCyan)+" "+text)
}
func (d *doctorReport) fail(text, action string) {
	fmt.Fprintln(d.out, "  "+config.Color("✗", config.ColorRed)+" "+text)
	d.issues = append(d.issues, action)
}

func (d *doctorReport) summary() int {
	remaining := append(d.issues, d.manual...)
	fmt.Fprintln(d.out)
	color := config.ColorGreen
	if len(remaining) > 0 {
		color = config.ColorYellow
	}
	fmt.Fprintln(d.out, config.Color(strings.Repeat("─", 60), color))
	if d.fix && d.fixed > 0 {
		fmt.Fprintf(d.out, "  Fixed %d issue(s).", d.fixed)
		if len(remaining) > 0 {
			fmt.Fprintf(d.out, " %d issue(s) require manual intervention.", len(remaining))
		}
		fmt.Fprintln(d.out)
	} else if len(remaining) > 0 {
		fmt.Fprintf(d.out, "  Found %d issue(s) to address:\n", len(remaining))
	} else {
		fmt.Fprintln(d.out, config.Color("  All checks passed! 🎉", config.ColorGreen, config.ColorBold))
	}
	if d.fixed > 0 || len(remaining) > 0 {
		fmt.Fprintln(d.out)
	}
	for i, issue := range remaining {
		fmt.Fprintf(d.out, "  %d. %s\n", i+1, issue)
	}
	if len(remaining) > 0 {
		fmt.Fprintln(d.out)
	}
	if !d.fix && len(d.issues) > 0 {
		fmt.Fprintln(d.out, config.Color("  Tip: run 'hermes doctor --fix' to auto-fix what's possible.", config.ColorDim))
	}
	fmt.Fprintln(d.out)
	if len(remaining) > 0 {
		return 1
	}
	return 0
}

func cmdDoctor(c *Ctx) int {
	if id := strArg(c, "ack"); id != "" {
		return ackDoctorAdvisory(c, id)
	}
	d := doctorReport{out: c.Stdout, fix: boolArg(c, "fix")}
	fmt.Fprintln(c.Stdout)
	for _, line := range []string{"┌─────────────────────────────────────────────────────────┐", "│                 🩺 Hermes Doctor                        │", "└─────────────────────────────────────────────────────────┘"} {
		fmt.Fprintln(c.Stdout, config.Color(line, config.ColorCyan))
	}
	d.info("Local Go runtime checks. Python package, remote account and browser checks are not included.")
	if d.fix && setupManagedSystem() != "" {
		d.fix = false
		d.warn("This installation is managed. Automatic repairs are disabled.")
	}
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		cfg = pyval.NewMap()
	}
	d.section("MCP Server Security")
	d.checkMCP(cfg)
	d.section("Configuration Files")
	d.checkFiles(cfg, err)
	d.section("Auth Providers")
	d.checkAuth()
	d.section("Directory Structure")
	d.checkDirectories(cfg)
	d.checkStores()
	d.section("External Tools")
	for _, program := range []string{"git", "rg", "node"} {
		if _, err := exec.LookPath(program); err == nil {
			d.ok(program + " installed")
		} else {
			d.warn(program + " not found")
		}
	}
	backend := setupValue(cfg, "terminal.backend", "local")
	d.info("Terminal backend: " + backend)
	d.section("Memory Provider")
	d.info("Configured provider: " + setupValue(cfg, "memory.provider", "builtin"))
	if boolArg(c, "live") {
		d.checkLive(cfg)
	}
	return d.summary()
}

func (d *doctorReport) checkMCP(cfg *pyval.Map) {
	servers, _ := cfg.M["mcp_servers"].(*pyval.Map)
	if servers == nil || len(servers.Keys) == 0 {
		d.info("No MCP servers configured")
		return
	}
	for _, name := range servers.Keys {
		row, _ := servers.M[name].(*pyval.Map)
		if row == nil {
			d.fail("Malformed MCP server entry", "Check mcp_servers in config.yaml")
			continue
		}
		if endpoint, ok := row.M["url"]; ok {
			if _, err := mcp.ValidateRemoteURL(name, endpoint); err != nil {
				d.fail("Invalid MCP server URL", "Check mcp_servers URLs in config.yaml")
				continue
			}
			if strings.HasPrefix(authString(row, "url"), "http://") {
				d.warn("MCP server uses plain HTTP")
				continue
			}
		} else if authString(row, "command") == "" {
			d.fail("MCP server has no URL or command", "Check mcp_servers in config.yaml")
			continue
		}
		d.ok("MCP server configuration: " + name)
	}
}

func doctorCreatePrivate(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(file, text)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func doctorCredentialSource(cfg *pyval.Map) string {
	if model, ok := cfg.M["model"].(*pyval.Map); ok {
		if authString(model, "base_url") != "" || fallbackEntryKey(model) != "" {
			return "config.yaml"
		}
	}
	if len(configuredAuthEndpoints(cfg)) > 0 {
		return "config.yaml"
	}
	dot := dotenv.ParseFile(home.EnvPath())
	for _, entry := range authCatalog.Providers {
		for _, env := range entry.Env {
			if authVariable(dot, env) != "" {
				return "environment"
			}
		}
	}
	if pool, err := oauth.DefaultStore().ReadCredentialPool(); err == nil {
		for _, key := range pool.Keys {
			if rows, _ := authRows(pool, key); len(rows) > 0 {
				return "credential pool"
			}
		}
	}
	return ""
}

func (d *doctorReport) checkFiles(cfg *pyval.Map, configErr error) {
	prefix := home.Display()
	env := home.EnvPath()
	if st, err := os.Stat(env); err == nil && st.Mode().IsRegular() {
		d.ok(prefix + "/.env file exists")
		if source := doctorCredentialSource(cfg); source != "" {
			d.ok("API key or custom endpoint configured (" + source + ")")
		} else {
			d.warn("No API key found in " + prefix + "/.env, config.yaml or the credential pool")
			d.issues = append(d.issues, "Run 'hermes setup' to configure API keys")
		}
	} else if d.fix && os.IsNotExist(err) && doctorCreatePrivate(env, "") == nil {
		d.fixed++
		d.ok("Created empty " + prefix + "/.env")
		d.info("Run 'hermes setup' to configure API keys")
	} else {
		d.fail(prefix+"/.env file missing", "Run 'hermes setup' to create .env")
		d.info("Run 'hermes setup' to create one")
	}
	if configErr != nil {
		d.fail("Could not read config.yaml", "Check config.yaml syntax and file permissions")
		return
	}
	if _, err := os.Stat(home.ConfigPath()); err == nil {
		d.ok(prefix + "/config.yaml exists")
	} else if d.fix && os.IsNotExist(err) {
		if err := doctorSeedConfig(home.ConfigPath()); err == nil {
			d.ok("Created " + prefix + "/config.yaml from cli-config.yaml.example")
			d.fixed++
		} else {
			d.fail("Could not create config.yaml", "Check config.yaml permissions")
		}
	} else {
		d.warn("config.yaml not found (using defaults)")
	}
	name := strings.ToLower(setupValue(cfg, "model.provider", ""))
	if name != "" && name != "auto" && name != "moa" && name != "custom" && name != "openai" {
		if _, known := authCatalog.Providers[authProviderName(name)]; !known && configuredAuthEndpoints(cfg)[name] == nil {
			d.warn("Unknown model provider in config.yaml")
			d.manual = append(d.manual, "Run 'hermes model' to select a known provider")
		}
	}
	if legacy := setupValue(cfg, "session_reset.mode", ""); legacy == "idle" || legacy == "daily" {
		d.warn("Legacy session_reset timers require the session reset plugin")
		d.manual = append(d.manual, "Check session_reset.mode and the session reset plugin")
	}
}

func (d *doctorReport) checkAuth() {
	store := oauth.DefaultStore()
	doc, err := store.Load()
	if err != nil {
		d.fail("Could not load auth.json", "Check auth.json permissions and format")
		return
	}
	for _, entry := range []struct{ id, title string }{{"nous", "Nous Portal auth"}, {"openai-codex", "OpenAI Codex auth"}, {"minimax-oauth", "MiniMax OAuth"}, {"xai-oauth", "xAI OAuth"}} {
		state, _ := store.ProviderStateWithSource(doc, entry.id)
		token, _ := fallbackStoredKey(entry.id)
		if token != "" || authString(state, "refresh_token") != "" {
			d.ok(entry.title + " (logged in)")
		} else {
			d.warn(entry.title + " (not logged in)")
		}
	}
}

func (d *doctorReport) checkDirectories(cfg *pyval.Map) {
	subdirs := []string{"", "cron", "sessions", "logs", "skills"}
	if setupValue(cfg, "memory.memory_enabled", "True") != "False" || setupValue(cfg, "memory.user_profile_enabled", "True") != "False" {
		subdirs = append(subdirs, "memories")
	}
	for _, name := range subdirs {
		path := filepath.Join(home.Dir(), name)
		label := home.Display() + " directory"
		if name != "" {
			label = home.Display() + "/" + name + "/"
		}
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			d.ok(label + " exists")
		} else if d.fix && os.IsNotExist(err) && os.MkdirAll(path, 0700) == nil {
			d.ok("Created " + label)
			d.fixed++
		} else if os.IsNotExist(err) {
			d.warn(label + " not found (will be created on first use)")
		} else {
			d.fail(label+" is not accessible", "Check permissions on "+label)
		}
	}
	soul := filepath.Join(home.Dir(), "SOUL.md")
	if st, err := os.Stat(soul); err == nil && st.Mode().IsRegular() {
		d.ok(home.Display() + "/SOUL.md exists")
	} else if d.fix && os.IsNotExist(err) && doctorCreatePrivate(soul, "# Hermes Agent Persona\n\n<!-- Edit this file to customize how Hermes communicates. -->\n\nYou are Hermes, a helpful AI assistant.\n") == nil {
		d.ok("Created " + home.Display() + "/SOUL.md with basic template")
		d.fixed++
	} else {
		d.warn(home.Display() + "/SOUL.md not found (create it to give Hermes a custom personality)")
	}
}

func (d *doctorReport) checkStores() {
	path := store.DefaultPath(home.Dir())
	if store.Exists(path) {
		report, err := store.CheckSessionStore(path)
		if err != nil || report.Reason != "" {
			d.fail("Session store needs attention", "Run 'hermes sessions repair' to inspect state.db")
		} else {
			d.ok("Session store is healthy")
		}
	} else {
		d.info("No state.db yet")
	}
	file := filepath.Join(home.Dir(), "cron", "jobs.json")
	if _, err := os.Stat(file); err == nil {
		cs := cronStore()
		if jobs, err := cs.ActiveRecords(); err != nil {
			d.fail("Could not read cron jobs", "Check cron/jobs.json syntax and file permissions")
		} else {
			count := 0
			for _, job := range jobs {
				count += len(cs.DoctorIssues(job))
			}
			if count > 0 {
				d.warn(fmt.Sprintf("%d cron issue(s). Run 'hermes cron doctor' for details.", count))
			} else {
				d.ok("Cron store is healthy")
			}
		}
	}
}

var doctorProbeEndpoint = func(url string) string { return url }

type doctorProbe struct{ name, url, env, scheme string }

func (d *doctorReport) checkLive(cfg *pyval.Map) {
	d.section("Live Backend Probes (opt-in, real calls)")
	seconds, err := strconv.ParseFloat(setupValue(cfg, "doctor.live_probe_timeout", "10"), 64)
	if err != nil || !(seconds > 0) {
		seconds = 10
	}
	client := authGrantClient()
	client.Timeout = time.Duration(min(120, max(1, seconds)) * float64(time.Second))
	for _, probe := range []doctorProbe{
		{"Firecrawl", "https://api.firecrawl.dev/v2/team/credit-usage", "FIRECRAWL_API_KEY", "Bearer"},
		{"FAL", "https://fal.ai/api/models?page=1", "FAL_KEY", "Key"},
	} {
		d.metadataProbe(client, probe)
	}
	d.info("Browser launch probes are unavailable in this Go runtime.")
	d.probeMCP(cfg, client.Timeout)
	audio := map[string]doctorProbe{
		"openai":     {"", "https://api.openai.com/v1/models", "OPENAI_API_KEY", "Bearer"},
		"groq":       {"", "https://api.groq.com/openai/v1/models", "GROQ_API_KEY", "Bearer"},
		"elevenlabs": {"", "https://api.elevenlabs.io/v1/voices", "ELEVENLABS_API_KEY", "xi"},
	}
	for _, kind := range []string{"tts", "stt"} {
		name := strings.ToLower(setupValue(cfg, kind+".provider", "local"))
		probe, ok := audio[name]
		if !ok {
			d.info(strings.ToUpper(kind) + " (no supported remote backend to probe)")
			continue
		}
		probe.name = strings.ToUpper(kind)
		d.metadataProbe(client, probe)
	}
}

func (d *doctorReport) metadataProbe(client *http.Client, probe doctorProbe) {
	key, _ := config.GetEnvValuePreferDotenv(probe.env)
	if strings.TrimSpace(key) == "" {
		d.info(probe.name + " (not configured)")
		return
	}
	req, err := http.NewRequest(http.MethodGet, doctorProbeEndpoint(probe.url), nil)
	if err != nil {
		d.fail(probe.name+" (invalid URL)", "Check the "+probe.name+" endpoint")
		return
	}
	if probe.scheme == "xi" {
		req.Header.Set("xi-api-key", key)
	} else {
		req.Header.Set("Authorization", probe.scheme+" "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		d.fail(probe.name+" (request failed)", "Live probe failed: "+probe.name)
		return
	}
	resp.Body.Close()
	detail := fmt.Sprintf("%s (HTTP %d)", probe.name, resp.StatusCode)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		d.ok(detail)
		return
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		detail = fmt.Sprintf("%s (HTTP %d — check %s)", probe.name, resp.StatusCode, probe.env)
	}
	d.fail(detail, "Live probe failed: "+detail)
}

// Publish the seed only if no other writer created the file concurrently.
// A dangling symlink at config.yaml must not become a write to another path.
func doctorSeedConfig(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(path), ".doctor-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, "config.yaml")
	if err := config.SeedConfigFile(staged); err != nil {
		return err
	}
	return os.Link(staged, path)
}

func (d *doctorReport) probeMCP(cfg *pyval.Map, timeout time.Duration) {
	lookup := func(name string) string { v, _ := config.GetEnvValuePreferDotenv(name); return v }
	for _, server := range mcp.ServersFromUserConfig(cfg) {
		if !mcp.ServerEnabled(server) {
			continue
		}
		label := "MCP: " + server.Name
		if !server.HasURL {
			d.info(label + " (local command not launched)")
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		session, err := mcp.ConnectHTTP(ctx, server, lookup)
		if err != nil {
			cancel()
			d.fail(label+" (connection failed)", "Live probe failed: "+label)
			continue
		}
		d.ok(fmt.Sprintf("%s (%d tool(s))", label, len(session.Tools)))
		_ = session.Close()
		cancel()
	}
}
