package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official _API_KEYS insertion order, plus Anthropic last.
var apiKeyRows = []struct {
	Label string
	Env   []string
}{
	{"OpenRouter", []string{"OPENROUTER_API_KEY"}},
	{"OpenAI", []string{"OPENAI_API_KEY"}},
	{"Google / Gemini", []string{"GOOGLE_API_KEY", "GEMINI_API_KEY"}},
	{"DeepSeek", []string{"DEEPSEEK_API_KEY"}},
	{"xAI / Grok", []string{"XAI_API_KEY"}},
	{"NVIDIA NIM", []string{"NVIDIA_API_KEY"}},
	{"Z.AI / GLM", []string{"GLM_API_KEY"}},
	{"Kimi", []string{"KIMI_API_KEY"}},
	{"StepFun Step Plan", []string{"STEPFUN_API_KEY"}},
	{"MiniMax", []string{"MINIMAX_API_KEY"}},
	{"MiniMax-CN", []string{"MINIMAX_CN_API_KEY"}},
	{"DeepInfra", []string{"DEEPINFRA_API_KEY"}},
	{"Firecrawl", []string{"FIRECRAWL_API_KEY"}},
	{"Tavily", []string{"TAVILY_API_KEY"}},
	{"Perplexity", []string{"PERPLEXITY_API_KEY"}},
	{"Keenable", []string{"KEENABLE_API_KEY"}},
	{"Browser Use", []string{"BROWSER_USE_API_KEY"}},
	{"Browserbase", []string{"BROWSERBASE_API_KEY"}},
	{"FAL", []string{"FAL_KEY"}},
	{"ElevenLabs", []string{"ELEVENLABS_API_KEY"}},
	{"GitHub", []string{"GITHUB_TOKEN"}},
	{"Anthropic", []string{"ANTHROPIC_API_KEY"}},
}

var apiKeyProviderRows = []struct {
	Label string
	Env   []string
}{
	{"Z.AI / GLM", []string{"GLM_API_KEY", "ZAI_API_KEY", "Z_AI_API_KEY"}},
	{"Kimi / Moonshot", []string{"KIMI_API_KEY"}},
	{"StepFun Step Plan", []string{"STEPFUN_API_KEY"}},
	{"MiniMax", []string{"MINIMAX_API_KEY"}},
	{"MiniMax (China)", []string{"MINIMAX_CN_API_KEY"}},
	{"DeepInfra", []string{"DEEPINFRA_API_KEY"}},
}

const (
	defaultSandboxImage = "nousresearch/hermes-sandbox:desktop"
	defaultVercelImage  = "vercel/sandbox/universal:latest"
	pythonNA            = "n/a (hermes-agent-go)"
)

// FullStatus is the local, secret-safe input to official `hermes status --full`
// typography. Callers must not put raw credentials in these fields.
type FullStatus struct {
	Project          string
	EnvExists        bool
	Model            string
	Provider         string
	Gateway          Snapshot
	Manager          string
	ServiceInstalled bool
	ServiceRunning   bool
	Jobs             string
	SessionsActive   string
	SessionsLast     string
	// Platforms is the bundled catalog with Configured set; used for the
	// Messaging Platforms section. ConnectedLabels is used only by the summary.
	Platforms     []PlatformView
	Authenticated map[string]bool
	DeepChecks    string
}

// CollectFullStatus reads local files and env only. It never dials, listens,
// starts a service, dumps journalctl, or probes a port.
func CollectFullStatus() FullStatus {
	h := home.Dir()
	snap := ProbeHome(h)
	svc := ProbeService()
	manager := svc.Manager
	if manager == "" {
		manager = snap.Manager
		if manager == "" {
			manager = "manual process"
		}
	}
	return FullStatus{
		Project:          projectDisplay(),
		EnvExists:        fileExists(home.EnvPath()),
		Model:            ConfiguredModelLabel(),
		Provider:         ConfiguredProviderLabel(),
		Gateway:          snap,
		Manager:          manager,
		ServiceInstalled: svc.Installed,
		ServiceRunning:   svc.Running,
		Jobs:             CronJobSummary(h),
		SessionsActive:   SessionActiveLine(h),
		SessionsLast:     SessionLastActivity(h),
		Platforms:        ConfiguredPlatforms(),
	}
}

func projectDisplay() string {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return "n/a (hermes-agent-go)"
	}
	return filepath.Dir(exe)
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// RedactKey is official config.redact_key with NO_COLOR empty typography.
func RedactKey(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(not set)"
	}
	return config.MaskSecret(value)
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		v, ok := config.GetEnvValuePreferDotenv(k)
		if ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func section(title string) string {
	return "\n◆ " + title + "\n"
}

func row(name string, ok bool, text string, width int, sep string) string {
	if width <= 0 {
		width = 12
	}
	if sep == "" {
		sep = "  "
	}
	return fmt.Sprintf("  %-*s%s%s %s\n", width, name, sep, checkMark(ok), text)
}

func detail(label, value string) string {
	return fmt.Sprintf("    %-12s%s\n", label, value)
}

func envFlag(ok bool) (bool, string) {
	if ok {
		return true, "exists"
	}
	return false, "not found"
}

// FormatFullStatus renders the expanded view. Only --deep supplies DeepChecks.
func FormatFullStatus(s FullStatus) string {
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(statusHeaderTop + "\n")
	b.WriteString(statusHeaderMid + "\n")
	b.WriteString(statusHeaderBot + "\n")

	b.WriteString(section("Environment"))
	project := s.Project
	if project == "" {
		project = "n/a (hermes-agent-go)"
	}
	b.WriteString(kv("Project:", project) + "\n")
	b.WriteString(kv("Python:", pythonNA) + "\n")
	exists, existText := envFlag(s.EnvExists)
	b.WriteString(kvFlag(".env file:", exists, existText, existText) + "\n")
	model := s.Model
	if model == "" {
		model = "(not set)"
	}
	provider := s.Provider
	if provider == "" {
		provider = "auto"
	}
	b.WriteString(kv("Model:", model) + "\n")
	b.WriteString(kv("Provider:", provider) + "\n")

	b.WriteString(section("API Keys"))
	for _, r := range apiKeyRows {
		val := firstEnv(r.Env...)
		// RedactKey never returns the raw secret.
		b.WriteString(row(r.Label, val != "", RedactKey(val), 12, "  "))
	}

	b.WriteString(section("Auth Providers"))
	for _, auth := range []struct{ id, label, login string }{
		{"nous", "Nous Portal", "hermes portal"},
		{"openai-codex", "OpenAI Codex", "hermes model"},
		{"qwen-oauth", "Qwen OAuth", "hermes model"},
		{"minimax-oauth", "MiniMax OAuth", "hermes auth add minimax-oauth"},
		{"xai-oauth", "xAI OAuth", "hermes auth add xai-oauth"},
	} {
		connected := s.Authenticated[auth.id]
		msg := "not logged in (run: " + auth.login + ")"
		if connected {
			msg = "logged in"
		}
		b.WriteString(row(auth.label, connected, msg, 12, "  "))
	}

	b.WriteString(section("API-Key Providers"))
	for _, r := range apiKeyProviderRows {
		ok := firstEnv(r.Env...) != ""
		text := "not configured (run: hermes model)"
		if ok {
			text = "configured"
		}
		b.WriteString(row(r.Label, ok, text, 16, " "))
	}

	b.WriteString(section("Terminal Backend"))
	b.WriteString(formatTerminal())

	b.WriteString(section("Messaging Platforms"))
	plats := s.Platforms
	if plats == nil {
		plats = ConfiguredPlatforms()
	}
	for _, p := range plats {
		b.WriteString(row(p.Label, p.Configured, _configured(p.Configured), 12, "  "))
	}

	b.WriteString(section("Gateway Service"))
	running := s.Gateway.Running || s.ServiceRunning
	on, off := "running", "stopped"
	b.WriteString(kvFlag("Status:", running, on, off) + "\n")
	manager := s.Manager
	if manager == "" {
		manager = "manual process"
	}
	b.WriteString(kv("Manager:", manager) + "\n")
	if len(s.Gateway.PIDs) > 0 {
		ids := make([]string, len(s.Gateway.PIDs))
		for i, p := range s.Gateway.PIDs {
			ids[i] = fmt.Sprintf("%d", p)
		}
		b.WriteString(kv("PID(s):", strings.Join(ids, ", ")) + "\n")
	}
	if s.ServiceInstalled && !running && !s.ServiceRunning {
		b.WriteString(kv("Service:", "installed but stopped") + "\n")
	}

	b.WriteString(section("Scheduled Jobs"))
	jobs := s.Jobs
	if jobs == "" {
		jobs = "0"
	}
	b.WriteString(kv("Jobs:", jobs) + "\n")

	b.WriteString(section("Sessions"))
	active := s.SessionsActive
	if active == "" {
		active = "0"
	}
	b.WriteString(kv("Active:", active) + "\n")
	if s.SessionsLast != "" {
		// official: print(f"  Last activity:{relative_time(freshest):>13}")
		fmt.Fprintf(&b, "  Last activity:%13s\n", s.SessionsLast)
	}

	b.WriteByte('\n')
	if s.DeepChecks != "" {
		b.WriteString(s.DeepChecks)
		b.WriteByte('\n')
	}
	b.WriteString(strings.Repeat("─", 60) + "\n")
	b.WriteString("  Run 'hermes doctor' for detailed diagnostics\n")
	b.WriteString("  Run 'hermes setup' to configure\n")
	b.WriteByte('\n')
	return b.String()
}

func _configured(ok bool) string {
	if ok {
		return "configured"
	}
	return "not configured"
}

func formatTerminal() string {
	backend := strings.TrimSpace(os.Getenv("TERMINAL_ENV"))
	if backend == "" {
		if user, err := config.LoadUser(home.ConfigPath()); err == nil && user != nil {
			if raw, ok := user.Get("terminal"); ok {
				if m, ok := raw.(*pyval.Map); ok {
					if v, ok := m.Get("backend"); ok {
						backend = strings.TrimSpace(strOf(v))
					}
				}
			}
		}
	}
	if backend == "" {
		backend = "local"
	}
	var b strings.Builder
	b.WriteString(kv("Backend:", backend) + "\n")
	switch backend {
	case "ssh":
		b.WriteString(terminalLine("SSH Host:", firstEnvOrUnset("TERMINAL_SSH_HOST")))
		b.WriteString(terminalLine("SSH User:", firstEnvOrUnset("TERMINAL_SSH_USER")))
	case "docker":
		b.WriteString(terminalLine("Docker Image:", envOrDefault("TERMINAL_DOCKER_IMAGE", defaultSandboxImage)))
	case "daytona":
		b.WriteString(terminalLine("Daytona Image:", envOrDefault("TERMINAL_DAYTONA_IMAGE", defaultSandboxImage)))
	}
	sudo := firstEnv("SUDO_PASSWORD")
	b.WriteString(kvFlag("Sudo:", sudo != "", "enabled", "disabled") + "\n")
	return b.String()
}

func terminalLine(label, value string) string {
	return fmt.Sprintf("  %-13s %s\n", label, value)
}

func firstEnvOrUnset(key string) string {
	v := firstEnv(key)
	if v == "" {
		return "(not set)"
	}
	return v
}

func envOrDefault(key, def string) string {
	v, ok := config.GetEnvValue(key)
	if !ok {
		return def
	}
	// Official empty-counts-as-unset is false for docker/daytona: a set-but-empty
	// env var is printed as empty rather than falling back.
	return v
}

// goOS is wrapped for tests; production uses runtime.GOOS.
var goOS = runtime.GOOS
