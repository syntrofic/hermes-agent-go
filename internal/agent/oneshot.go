// Package agent is the P4 minimal conversation path (oneshot / non-interactive).
package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/prompt"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// OneshotOpts is the non-interactive single-turn path (`hermes -z`, `hermes chat -q`).
type OneshotOpts struct {
	Query     string
	Model     string
	BaseURL   string
	APIKey    string
	Reasoning string
	Now       time.Time
	MaxTurns  int // 0 = from config / unlimited
	// ToolNames overrides the default 18-tool oneshot set (tests).
	ToolNames []string
	// Client, when set, is used instead of a new one (tests inject httptest).
	Client *chatcompletions.Client
	// Toolsets is official -t/--toolsets: only matching mcp_servers keys are started.
	Toolsets string
}

// RunOneshot sends one user query, runs the tool loop if the model emits
// tool_calls, prints only the final assistant text, and persists the session.
func RunOneshot(ctx context.Context, stdout, stderr io.Writer, opts OneshotOpts) int {
	if strings.TrimSpace(opts.Query) == "" {
		fmt.Fprintln(stderr, "hermes: oneshot query is empty")
		return 1
	}
	resolved, err := resolve(opts)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
	toolNames := opts.ToolNames
	if len(toolNames) == 0 {
		toolNames = tools.DefaultOneshotNames
	}
	toolList, err := tools.OpenAITools(toolNames)
	if err != nil {
		fmt.Fprintln(stderr, "hermes: tool schemas:", err)
		return 1
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	sessionID := NewSessionID(now)
	cwd, _ := os.Getwd()
	userHome, _ := os.UserHomeDir()
	tzName, loc := localZone(now)
	skillOpts := skills.ScanOpts{HermesHome: home.Dir(), Home: userHome, Cwd: cwd, Oneshot: true, ToolNames: toolNames}
	skillsIndex := skills.IndexForPrompt(skillOpts)
	if skillsIndex == "" && skills.ShouldFallbackToSnapshot(skillOpts) {
		skillsIndex = prompt.DefaultSkillsIndex()
	}
	sys := prompt.BuildSystemPrompt(prompt.Input{
		Model:            resolved.Model,
		Platform:         "cli",
		SessionID:        sessionID,
		Oneshot:          true,
		ToolNames:        toolNames,
		SkillsIndex:      skillsIndex,
		Now:              now,
		TimezoneName:     tzName,
		Location:         loc,
		Home:             userHome,
		HermesHome:       home.Dir(),
		Cwd:              cwd,
		HostOS:           hostOS(),
		SkipContextFiles: true,
	})
	req := chatcompletions.NewOneshotRequest(resolved.Model, sys, opts.Query, resolved.Reasoning, toolList)
	client := opts.Client
	if client == nil {
		client = &chatcompletions.Client{BaseURL: resolved.BaseURL, APIKey: resolved.APIKey}
	} else if client.BaseURL == "" {
		client.BaseURL = resolved.BaseURL
	}
	toolEnv := tools.Env{
		Cwd:        cwd,
		Home:       userHome,
		HermesHome: home.Dir(),
		ValidNames: toolNames,
		State:      tools.NewSessionState(),
	}
	// Official ensure_mcp_discovery_before_agent_build (single_query): start validated
	// stdio servers, wait up to mcp_single_query_discovery_timeout, stop when this
	// oneshot returns. HTTP/SSE is never dialed. Failures stay off stdout.
	mcpRes := mcp.Discover(ctx, mcp.DiscoverOpts{
		SingleQuery: true,
		AllowNames:  mcp.ParseToolsets(opts.Toolsets),
	})
	if mcpRes != nil {
		defer mcpRes.Close()
		if mcpRes.Runtime != nil && len(mcpRes.Runtime.PrefixedNames()) > 0 {
			toolEnv.MCP = mcpRes.Runtime
		}
	}
	loop, err := RunLoop(ctx, LoopOpts{
		Client:     client,
		Request:    req,
		MaxTurns:   resolved.MaxTurns,
		ToolEnv:    toolEnv,
		ValidNames: toolNames,
	})
	if err != nil {
		fmt.Fprintln(stderr, "hermes:", err)
		return 1
	}
	if err := persistSession(sessionID, resolved.Model, loop.Messages, now); err != nil {
		fmt.Fprintln(stderr, "hermes: persist session:", err)
	}
	fmt.Fprintln(stdout, loop.Final)
	return 0
}

type resolved struct {
	Model, BaseURL, APIKey, Reasoning string
	MaxTurns                          int
}

func resolve(opts OneshotOpts) (resolved, error) {
	r := resolved{
		Model:     strings.TrimSpace(opts.Model),
		BaseURL:   strings.TrimSpace(opts.BaseURL),
		APIKey:    strings.TrimSpace(opts.APIKey),
		Reasoning: strings.TrimSpace(opts.Reasoning),
	}
	cfg, _ := config.Load(home.ConfigPath())
	if r.Model == "" && cfg != nil {
		r.Model = scalar(cfg, "model")
	}
	if r.BaseURL == "" {
		r.BaseURL = strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
	}
	if r.BaseURL == "" && cfg != nil {
		if v, ok := config.GetNested(cfg, []string{"model", "base_url"}); ok {
			r.BaseURL = strings.TrimSpace(pyval.Str(v))
		}
	}
	if r.APIKey == "" {
		r.APIKey = firstEnv("OPENAI_API_KEY", "OPENROUTER_API_KEY")
	}
	if r.Reasoning == "" {
		r.Reasoning = "medium"
	}
	r.MaxTurns = opts.MaxTurns
	if r.MaxTurns == 0 && cfg != nil {
		if v, ok := config.GetNested(cfg, []string{"agent", "max_turns"}); ok {
			r.MaxTurns = resolveTurnLimit(v)
		}
	}
	if r.Model == "" {
		return r, fmt.Errorf("hermes: no model configured (pass -m/--model or `hermes config set model <id>`)")
	}
	if r.BaseURL == "" {
		return r, fmt.Errorf("hermes: no API base URL configured (set OPENAI_BASE_URL or pass --base-url)")
	}
	return r, nil
}

func scalar(cfg *pyval.Map, key string) string {
	v, ok := cfg.Get(key)
	if !ok || v == nil {
		return ""
	}
	s := strings.TrimSpace(pyval.Str(v))
	if s == "None" || s == "null" {
		return ""
	}
	return s
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func persistSession(id, model string, messages []chatcompletions.Message, now time.Time) error {
	db, err := store.Open(store.DefaultPath(home.Dir()))
	if err != nil {
		return err
	}
	defer db.Close()
	ts := float64(now.UnixNano()) / 1e9
	if _, err := db.CreateSession(store.Session{ID: id, Source: "local", CreatedSource: "oneshot", Model: model, StartedAt: ts}); err != nil {
		return err
	}
	n := 0
	for _, m := range messages {
		if m.Role == "system" {
			continue
		}
		row := store.Message{SessionID: id, Role: m.Role, Content: m.Content, Timestamp: ts + float64(n)*0.001, ToolCallID: m.ToolCallID, ToolName: m.Name}
		if len(m.ToolCalls) > 0 {
			if b, err := json.Marshal(m.ToolCalls); err == nil {
				row.ToolCalls = string(b)
			}
		}
		if _, err := db.AppendMessage(row); err != nil {
			return err
		}
		n++
	}
	return nil
}

func resolveTurnLimit(raw any) int {
	if raw == nil {
		return 0
	}
	switch t := raw.(type) {
	case bool:
		return 0
	case int:
		if t <= 0 {
			return 0
		}
		return t
	case int64:
		if t <= 0 {
			return 0
		}
		return int(t)
	case float64:
		n := int(t)
		if n <= 0 {
			return 0
		}
		return n
	case string:
		s := strings.TrimSpace(strings.ToLower(t))
		if s == "" || s == "none" || s == "null" || s == "unlimited" || s == "infinite" || s == "infinity" || s == "inf" || s == "-1" || s == "0" {
			return 0
		}
		var n int
		if _, err := fmt.Sscanf(s, "%d", &n); err != nil || n <= 0 {
			return 0
		}
		return n
	default:
		return 0
	}
}

// NewSessionID is official `%Y%m%d_%H%M%S_` + 6 hex chars (local time).
func NewSessionID(now time.Time) string {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		// fallback is still 6 hex-looking chars; not a secret
		h := now.UnixNano()
		return now.Format("20060102_150405_") + fmt.Sprintf("%06x", h&0xffffff)
	}
	return now.Format("20060102_150405_") + hex.EncodeToString(b[:])
}

func localZone(now time.Time) (string, *time.Location) {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	name, _ := now.Zone()
	if name == "" {
		name = loc.String()
	}
	// Prefer IANA when the location is a named zone (UTC, Asia/Shanghai, …).
	if loc.String() != "" && loc.String() != "Local" {
		return loc.String(), loc
	}
	return name, loc
}

func hostOS() string {
	switch runtime.GOOS {
	case "darwin":
		return "Darwin"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	default:
		return runtime.GOOS
	}
}
