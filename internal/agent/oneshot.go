// Package agent is the P4 minimal conversation path (oneshot / non-interactive).
package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/estop"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/personality"
	"github.com/syntrofic/hermes-agent-go/internal/prompt"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/anthropicmessages"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/provider/codexresponses"
	"github.com/syntrofic/hermes-agent-go/internal/provider/gemininative"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
	"github.com/syntrofic/hermes-agent-go/internal/vault"
)

// OneshotOpts is the non-interactive single-turn path (`hermes -z`, `hermes chat -q`).
type OneshotOpts struct {
	// OpenMCP is set only by a local gateway with a profile-bound MCP pool.
	OpenMCP func(context.Context, string, []string) (*mcp.Runtime, func())
	// Images contains validated in-memory user media, never paths or remote URLs.
	Images []chatcompletions.Image
	// A gateway already owns the lease while its admission is running.
	Turn    *store.ResumeTurn
	CWD     string
	OnDelta func(string)
	// ChatState is owned by the REPL, which releases processes on session switch or exit.
	ChatState *tools.SessionState
	Clarify   tools.ClarifyCallback
	Desktop   tools.DesktopUI
	// VaultPrompt and VaultApproval belong to the current interactive surface.
	VaultPrompt      func(string, map[string]any) (map[string]any, bool)
	VaultApproval    func(string, string) (bool, bool)
	VaultUnlockOwner string
	// ComputerApproval is the active surface's desktop-action approval hook.
	ComputerApproval func(pattern, title, description string) (choice string, answered bool)
	// Approval is the active surface's dangerous-command/protected-write hook.
	Approval func(pattern, title, description string) (choice string, answered bool)
	// Yolo is the session-scoped approval bypass. It never bypasses hard blocks.
	Yolo bool
	// Source is the session client surface used for GUI toolset fold-in.
	Source string
	// ProfileHome overrides the process-wide HERMES_HOME for this turn.
	ProfileHome string
	// ResumeID is the resolved live session, or empty for a fresh turn.
	ResumeID  string
	Query     string
	Model     string
	Provider  string
	BaseURL   string
	APIKey    string
	Reasoning string
	Now       time.Time
	MaxTurns  int // 0 = from config / unlimited
	// Checkpoints enables transparent filesystem snapshots for this turn.
	Checkpoints bool
	// ToolNames overrides the default 18-tool oneshot set (tests).
	ToolNames []string
	// RestrictTools makes ToolNames an exact allowlist, even when empty.
	// A restricted call does not discover extra servers or indirect tools.
	RestrictTools bool
	// Client, when set, is used instead of a new one (tests inject httptest).
	Client *chatcompletions.Client
	// Toolsets is the typed per-session selection. Empty means no pin; use
	// SelectedToolsets for an explicit zero-tool selection.
	Toolsets string
	// SelectedToolsets preserves a typed empty list from session policy.
	SelectedToolsets []string
	// ToolsetsSet distinguishes an explicit empty --toolsets value from an
	// omitted flag at API call sites.
	ToolsetsSet bool
}

// ToolsetsProvided reports whether the typed flag was present.
func (opts OneshotOpts) ToolsetsProvided() bool {
	return opts.ToolsetsSet || opts.Toolsets != ""
}

// RunOneshot sends one user query, runs the tool loop if the model emits
// tool_calls, prints only the final assistant text, and persists the session.
func RunOneshot(ctx context.Context, stdout, stderr io.Writer, opts OneshotOpts) int {
	if strings.TrimSpace(opts.Query) == "" {
		fmt.Fprintln(stderr, "hermes: oneshot query is empty")
		return 1
	}
	if opts.Turn == nil {
		if notice := estop.Reply(home.Dir()); notice != "" {
			fmt.Fprintln(stdout, notice)
			return 0
		}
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
	profileHome := opts.ProfileHome
	if profileHome == "" {
		profileHome = home.Dir()
	}
	userCfg, _ := config.Load(filepath.Join(profileHome, "config.yaml"))
	if userCfg == nil {
		userCfg = pyval.NewMap()
	}
	if opts.Source == "" && opts.Desktop != nil {
		opts.Source = "desktop"
	}
	toolNames := opts.ToolNames
	selectedToolsets := opts.SelectedToolsets
	if opts.ToolsetsProvided() {
		selectedToolsets = toolsets.ParseConfigStringList(opts.Toolsets)
		if selectedToolsets == nil {
			selectedToolsets = []string{}
		}
	}
	resolvedSelection := viewSelection(userCfg, opts.Source, selectedToolsets)
	if opts.RestrictTools {
		toolNames = make([]string, 0, len(opts.ToolNames))
		for _, name := range opts.ToolNames {
			switch name {
			case "tool_search", "tool_describe", "tool_call":
				continue
			}
			toolNames = append(toolNames, name)
		}
	} else if len(toolNames) == 0 {
		opts.SelectedToolsets = selectedToolsets
		selected, _ := agentToolNames(opts, userCfg)
		toolNames = selected
	}
	toolNames = applyKanbanWorkerSelection(toolNames, userCfg)
	toolNames = orderSelectedTools(toolNames)
	assembly := tools.AssembleToolNames(toolNames, userCfg)
	toolList, err := tools.OpenAITools(assembly.Names)
	if err != nil {
		fmt.Fprintln(stderr, "hermes: tool schemas:", err)
		return 1
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	sessionID := opts.ResumeID
	if sessionID == "" {
		sessionID = NewSessionID(now)
	}
	cwd := opts.CWD
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	userHome, _ := os.UserHomeDir()
	tzName, loc := localZone(now)
	skillOpts := skills.ScanOpts{HermesHome: profileHome, Home: userHome, Cwd: cwd, Oneshot: opts.ChatState == nil, ToolNames: toolNames}
	skillsIndex := skills.IndexForPrompt(skillOpts)
	if skillsIndex == "" && skills.ShouldFallbackToSnapshot(skillOpts) {
		skillsIndex = prompt.DefaultSkillsIndex()
	}
	sys := prompt.BuildSystemPrompt(prompt.Input{
		Model:            resolved.Model,
		Platform:         "cli",
		SessionID:        sessionID,
		Oneshot:          opts.ChatState == nil,
		ToolNames:        toolNames,
		SkillsIndex:      skillsIndex,
		Now:              now,
		TimezoneName:     tzName,
		Location:         loc,
		Home:             userHome,
		HermesHome:       profileHome,
		Cwd:              cwd,
		HostOS:           hostOS(),
		SkipContextFiles: true,
	})
	// Official: ephemeral_system_prompt is appended at API time (never cached into the stock tiers).
	ephemeral := personality.SessionEphemeral(userCfg)
	if opts.ResumeID == "" {
		sys = personality.ApplyEphemeral(sys, ephemeral)
	}
	req := chatcompletions.NewOneshotRequest(resolved.Model, sys, opts.Query, resolved.Reasoning, toolList)
	apiQuery := opts.Query
	if opts.ResumeID != "" {
		if notes := reactionNotes(opts.ResumeID, profileHome); notes != "" {
			apiQuery = notes + "\n\n" + opts.Query
			req.Messages[len(req.Messages)-1].Content = apiQuery
		}
	}
	req.Messages[len(req.Messages)-1].Images = opts.Images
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
		client = &chatcompletions.Client{OnDelta: opts.OnDelta, BaseURL: resolved.BaseURL, APIKey: resolved.APIKey, Headers: resolved.Headers}
	}
	toolEnv := tools.Env{
		Context:          ctx,
		Vision:           bindVision(ctx, resolved, opts),
		VisionNative:     nil,
		NonDispatcher:    opts.RestrictTools,
		Cwd:              cwd,
		Home:             userHome,
		HermesHome:       profileHome,
		ValidNames:       assembly.Names,
		Assembly:         &assembly,
		State:            opts.ChatState,
		Clarify:          opts.Clarify,
		Desktop:          opts.Desktop,
		VaultPrompt:      opts.VaultPrompt,
		VaultApproval:    opts.VaultApproval,
		VaultUnlockOwner: opts.VaultUnlockOwner,
		ComputerApproval: opts.ComputerApproval,
		Approval:         opts.Approval,
		Yolo:             opts.Yolo,
		TaskID:           sessionID,
		Checkpoints:      checkpoints.New(profileHome, cwd, opts.Checkpoints),
	}
	if allow := toolImageMode(userCfg, resolved.Provider, resolved.Model); allow != nil && *allow {
		toolEnv.VisionNative = bindNativeVision()
	}
	if toolEnv.State == nil {
		toolEnv.State = tools.NewFiniteSessionState()
		defer toolEnv.State.ReleaseProcesses()
		defer tools.ReleaseComputerUse(profileHome, sessionID)
	}
	defer approvals.Release(profileHome, sessionID)
	defer vault.ReleaseProfileSession(profileHome, opts.VaultUnlockOwner)
	var childTools []string
	if nameIn("terminal", toolNames) {
		childTools = append(childTools, "terminal")
		if nameIn("process_manage", toolNames) || (!opts.RestrictTools && len(opts.ToolNames) == 0) {
			childTools = append(childTools, "process_manage")
		}
	}
	toolEnv.SubagentRunner = MakeSubagentRunner(client, toolEnv, resolved.Model, childTools)
	// Standalone CLI turns own their connections. A local gateway may lend
	// a matching server pool until this turn releases its lease.
	if !opts.RestrictTools {
		names := mcp.ParseToolsets(strings.Join(resolvedSelection, ","))
		var runtime *mcp.Runtime
		if opts.OpenMCP != nil {
			var release func()
			runtime, release = opts.OpenMCP(ctx, cwd, names)
			if release != nil {
				defer release()
			}
		} else if result := mcp.Discover(ctx, mcp.DiscoverOpts{SingleQuery: true, AllowNames: names}); result != nil {
			defer result.Close()
			runtime = result.Runtime
		}
		if runtime != nil && len(runtime.PrefixedNames()) > 0 {
			toolEnv.MCP = runtime
			runtime.SetImagePolicy(userCfg, toolEnv.DelegateDepth > 0)
			runtime.SetSessionID(sessionID)
		}
	}
	loopOpts := LoopOpts{
		Client:            client,
		Request:           req,
		MaxTurns:          resolved.MaxTurns,
		ToolEnv:           toolEnv,
		ValidNames:        assembly.Names,
		StoredUserContent: opts.Query,
		APIUserContent:    apiQuery,
		AllowToolImages:   toolImageMode(userCfg, resolved.Provider, resolved.Model),
	}
	var loop LoopResult
	if opts.ResumeID != "" {
		loop, err = runResumedLoop(ctx, loopOpts, sessionID, now, ephemeral, opts.Turn, profileHome)
	} else {
		loop, err = RunLoop(ctx, loopOpts)
	}
	if err != nil {
		fmt.Fprintln(stderr, "hermes:", err)
		return 1
	}
	if opts.ResumeID == "" {
		if err := persistSession(sessionID, resolved.Model, loop.Messages, now, profileHome); err != nil {
			fmt.Fprintln(stderr, "hermes: persist session:", err)
		}
	}
	fmt.Fprintln(stdout, loop.Final)
	return 0
}

func orderSelectedTools(names []string) []string {
	set := map[string]bool{}
	for _, name := range names {
		set[name] = true
	}
	out := make([]string, 0, len(names))
	for _, name := range tools.DefaultOneshotNames {
		if set[name] {
			out = append(out, name)
			delete(set, name)
		}
	}
	for _, name := range names {
		if set[name] {
			out = append(out, name)
			delete(set, name)
		}
	}
	return out
}

type resolved struct {
	Model, BaseURL, APIKey, Reasoning, APIMode, Native string
	Provider                                           string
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
	r.Provider = rt.Provider
	if r.Reasoning == "" {
		r.Reasoning = "medium"
	}
	configPath := home.ConfigPath()
	if strings.TrimSpace(opts.ProfileHome) != "" {
		configPath = filepath.Join(opts.ProfileHome, "config.yaml")
	}
	cfg, _ := config.Load(configPath)
	r.MaxTurns = opts.MaxTurns
	if r.MaxTurns == 0 && cfg != nil {
		if v, ok := config.GetNested(cfg, []string{"agent", "max_turns"}); ok {
			r.MaxTurns = resolveTurnLimit(v)
		}
	}
	return r, nil
}

func persistSession(id, model string, messages []chatcompletions.Message, now time.Time, profileHome string) error {
	if profileHome == "" {
		profileHome = home.Dir()
	}
	db, err := store.Open(store.DefaultPath(profileHome))
	if err != nil {
		return err
	}
	defer db.Close()
	ts := float64(now.UnixNano()) / 1e9
	if _, err := db.CreateSession(store.Session{ID: id, Source: "local", CreatedSource: "oneshot", Model: model, StartedAt: ts}); err != nil {
		return err
	}
	for _, row := range storedConversationRows(id, messages, now) {
		if _, err := db.AppendMessage(row); err != nil {
			return err
		}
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
