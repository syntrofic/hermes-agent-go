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
	"github.com/syntrofic/hermes-agent-go/internal/personality"
	"github.com/syntrofic/hermes-agent-go/internal/prompt"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/anthropicmessages"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/provider/codexresponses"
	"github.com/syntrofic/hermes-agent-go/internal/provider/gemininative"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// OneshotOpts is the non-interactive single-turn path (`hermes -z`, `hermes chat -q`).
type OneshotOpts struct {
	Query     string
	Model     string
	Provider  string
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
		switch provider.ErrorCode(err) {
		case provider.CodeOAuth, provider.CodeUnsupported:
			return 70
		default:
			return 1
		}
	}
	if resolved.APIMode == provider.APIModeAnthropic && anthropicmessages.IsOAuthToken(resolved.APIKey) {
		fmt.Fprintln(stderr, "anthropic OAuth credentials: not implemented yet in hermes-agent-go (OAuth is deferred; see PARITY.md)")
		return 70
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
	// Official: ephemeral_system_prompt is appended at API time (never cached into the stock tiers).
	userCfg, _ := config.LoadUser(home.ConfigPath())
	sys = personality.ApplyEphemeral(sys, personality.SessionEphemeral(userCfg))
	req := chatcompletions.NewOneshotRequest(resolved.Model, sys, opts.Query, resolved.Reasoning, toolList)
	var client Completer
	if opts.Client != nil {
		client = opts.Client
		if opts.Client.BaseURL == "" {
			opts.Client.BaseURL = resolved.BaseURL
		}
	} else if resolved.APIMode == provider.APIModeAnthropic {
		client = &anthropicmessages.Client{BaseURL: resolved.BaseURL, APIKey: resolved.APIKey, Headers: resolved.Headers}
	} else if resolved.Native == "gemini" {
		client = &gemininative.Client{BaseURL: resolved.BaseURL, APIKey: resolved.APIKey, Headers: resolved.Headers}
	} else if resolved.APIMode == provider.APIModeResponses {
		client = &codexresponses.Client{BaseURL: resolved.BaseURL, APIKey: resolved.APIKey, Headers: resolved.Headers}
	} else {
		client = &chatcompletions.Client{BaseURL: resolved.BaseURL, APIKey: resolved.APIKey, Headers: resolved.Headers}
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
	Model, BaseURL, APIKey, Reasoning, APIMode, Native string
	Headers                                            map[string]string
	MaxTurns                                           int
}

func resolve(opts OneshotOpts) (resolved, error) {
	r := resolved{
		Reasoning: strings.TrimSpace(opts.Reasoning),
	}
	rt, err := provider.Resolve(provider.Input{
		Requested: opts.Provider,
		Model:     opts.Model,
		BaseURL:   opts.BaseURL,
		APIKey:    opts.APIKey,
	})
	if err != nil {
		return r, err
	}
	r.Model = rt.Model
	r.BaseURL = rt.BaseURL
	r.APIKey = rt.APIKey
	r.Headers = rt.Headers
	r.APIMode = rt.APIMode
	r.Native = rt.Native
	if r.Reasoning == "" {
		r.Reasoning = "medium"
	}
	cfg, _ := config.Load(home.ConfigPath())
	r.MaxTurns = opts.MaxTurns
	if r.MaxTurns == 0 && cfg != nil {
		if v, ok := config.GetNested(cfg, []string{"agent", "max_turns"}); ok {
			r.MaxTurns = resolveTurnLimit(v)
		}
	}
	return r, nil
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
