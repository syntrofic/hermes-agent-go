package tuigateway

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

//go:embed toolset_metadata.json
var toolsetMetadataJSON []byte

var gatewayTools struct {
	Descriptions map[string]string `json:"descriptions"`
	Toolsets     map[string]string `json:"toolsets"`
}

// The browser driver toolsets are registered lazily when the schema provider
// is first used. Keep this state local to the gateway process and its profile.
var toolsInitialized sync.Map
var toolsConfigMu sync.Mutex

func init() {
	if err := json.Unmarshal(toolsetMetadataJSON, &gatewayTools); err != nil {
		panic(err)
	}
	Register("tools.list", toolsetListHandler(true, 5031))
	Register("toolsets.list", toolsetListHandler(false, 5032))
	Register("tools.show", gatewayToolsShow)
	Register("tools.configure", gatewayToolsConfigure)
}

type gatewayToolView struct {
	home     string
	view     *toolsets.View
	enabled  toolsets.Set
	disabled []string
	all      bool
	desktop  bool
}

func gatewayAppSession(sid string) (dir, source string) {
	dir = home.Dir()
	liveMu.Lock()
	defer liveMu.Unlock()
	if s := liveByRuntime[sid]; s != nil {
		source = s.Source
		if s.ProfileHome != "" {
			dir = s.ProfileHome
		}
	}
	return
}

func loadGatewayToolView(params map[string]any) (gatewayToolView, error) {
	dir, source := gatewayAppSession(strOrEmpty(params["session_id"]))
	cfg, err := config.Load(filepath.Join(dir, "config.yaml"))
	if err != nil {
		return gatewayToolView{}, err
	}
	view := toolsets.NewView(cfg)
	result := gatewayToolView{home: dir, view: view, enabled: toolsets.Set{}, desktop: source == "desktop"}
	if agent, ok := cfg.M["agent"].(*pyval.Map); ok {
		result.disabled = toolsets.ParseConfigStringList(agent.M["disabled_toolsets"])
	}
	if pin := os.Getenv("HERMES_TUI_TOOLSETS"); strings.TrimSpace(pin) != "" {
		for _, name := range strings.Split(pin, ",") {
			name = strings.TrimSpace(name)
			if name == "*" || name == "all" {
				result.all = true
				result.enabled = toolsets.Set{}
				return result, nil
			}
			if view.Validate(name) {
				result.enabled[name] = true
				continue
			}
			for _, srv := range mcp.ServersFromUserConfig(cfg) {
				if srv.Name == name && mcp.ServerEnabled(srv) {
					result.enabled[name] = true
				}
			}
		}
		if len(result.enabled) > 0 {
			return result, nil
		}
	}
	result.enabled = view.PlatformTools(cfg, "cli", true)
	if len(result.enabled) == 0 {
		pt, _ := cfg.M["platform_toolsets"].(*pyval.Map)
		if pt == nil {
			result.all = true
		} else {
			_, explicit := toolsets.ParsePlatformToolsetsValue(pt.M["cli"])
			result.all = !explicit
		}
		return result, nil
	}
	if !slices.Contains(result.disabled, "project") {
		result.enabled["project"] = true
	}
	if result.desktop {
		result.enabled["desktop_ui"] = true
		for _, key := range []string{"catalog", "onboarding"} {
			if !slices.Contains(result.disabled, key) {
				result.enabled[key] = true
			}
		}
	}
	return result, nil
}

func toolsetListHandler(withTools bool, code int) Handler {
	return func(c Conn, rid any, params map[string]any) any {
		state, err := loadGatewayToolView(params)
		if err != nil {
			return Err(rid, code, err.Error())
		}
		descriptions := maps.Clone(gatewayTools.Descriptions)
		dynamic := map[string]toolsets.Set{}
		for key := range state.view.PluginKeys() {
			descriptions[key] = "Plugin toolset: " + key
		}
		if _, ready := toolsInitialized.Load(state.home); ready {
			for name, owner := range gatewayTools.Toolsets {
				if owner == "" {
					continue
				}
				if _, ok := descriptions[owner]; !ok {
					descriptions[owner] = "Plugin toolset: " + owner
				}
				if dynamic[owner] == nil {
					dynamic[owner] = state.view.Resolve(owner)
				}
				dynamic[owner][name] = true
			}
		}
		rows := make([]any, 0, len(descriptions))
		for _, name := range slices.Sorted(maps.Keys(descriptions)) {
			toolsForName := state.view.Resolve(name).Sorted()
			if extra := dynamic[name]; extra != nil {
				toolsForName = extra.Sorted()
			}
			row := map[string]any{"name": name, "description": descriptions[name], "tool_count": len(toolsForName),
				"enabled": len(state.enabled) == 0 || state.enabled[name]}
			if withTools {
				row["tools"] = toolsForName
			}
			rows = append(rows, row)
		}
		return OK(rid, map[string]any{"toolsets": rows})
	}
}

func gatewayToolsShow(c Conn, rid any, params map[string]any) any {
	state, err := loadGatewayToolView(params)
	if err != nil {
		return Err(rid, 5034, err.Error())
	}
	toolsInitialized.Store(state.home, true)
	selection := toolsets.Set{}
	if state.all {
		selection = state.view.Resolve("all")
	} else {
		state.view.ApplySelection(selection, state.enabled.Sorted(), false)
	}
	state.view.ApplySelection(selection, state.disabled, true)
	groups := map[string][]any{}
	total := 0
	for _, name := range selection.Sorted() {
		if !gatewayToolAvailable(name, selection, state.desktop) {
			continue
		}
		schema, err := tools.LoadFunction(name)
		if err != nil {
			continue
		}
		desc, _ := schema["description"].(string)
		desc, _, _ = strings.Cut(desc, "\n")
		if i := strings.Index(desc, ". "); i >= 0 {
			desc = desc[:i+1]
		}
		set := gatewayTools.Toolsets[name]
		if set == "" {
			set = "unknown"
		}
		groups[set] = append(groups[set], map[string]any{"name": name, "description": desc})
		total++
	}
	sections := make([]any, 0, len(groups))
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		sections = append(sections, map[string]any{"name": key, "tools": groups[key]})
	}
	return OK(rid, map[string]any{"sections": sections, "total": total})
}

// Show the pre-deferral catalog, including process_manage and the tools
// reached through tool_search. Configuration writes never grant execution.
func gatewayToolAvailable(name string, selection toolsets.Set, desktop bool) bool {
	switch name {
	case "browser_exec":
		return selection["terminal"]
	case "browser_cdp", "browser_dialog":
		return os.Getenv("BROWSER_CDP_URL") != ""
	case "web_search", "web_extract":
		return os.Getenv("FIRECRAWL_API_KEY") != "" || os.Getenv("BRAVE_SEARCH_API_KEY") != "" || os.Getenv("TAVILY_API_KEY") != ""
	case "vision_analyze", "video_analyze", "image_generate", "video_generate", "xai_video_edit", "xai_video_extend":
		return os.Getenv("OPENROUTER_API_KEY") != "" || os.Getenv("OPENAI_API_KEY") != ""
	case "x_search":
		return os.Getenv("XAI_API_KEY") != ""
	case "computer_use", "cronjob_manage":
		return false
	case "discord", "discord_admin":
		return os.Getenv("DISCORD_BOT_TOKEN") != ""
	}
	switch gatewayTools.Toolsets[name] {
	case "desktop_ui", "catalog", "onboarding":
		return desktop
	}
	return true
}

func gatewayToolsConfigure(c Conn, rid any, params map[string]any) any {
	toolsConfigMu.Lock()
	defer toolsConfigMu.Unlock()
	dir := home.Dir()
	sid := strOrEmpty(params["session_id"])
	var session *liveSession
	if sid != "" {
		liveMu.Lock()
		defer liveMu.Unlock()
		session = liveByRuntime[sid]
		if session == nil {
			return Err(rid, 4001, "session not found")
		}
		if session.Running {
			return Err(rid, 4009, "session busy — Hermes is still replying. Stop the current reply first (Stop button, or Ctrl+C in a terminal), then run /tools.")
		}
		if session.ProfileHome != "" {
			dir = session.ProfileHome
		}
	}
	action := strings.ToLower(strings.TrimSpace(strOrEmpty(params["action"])))
	if action != "disable" && action != "enable" {
		return Err(rid, 4017, "unknown tools action: "+action)
	}
	rawNames := toolsets.ParseConfigStringList(params["names"])
	if typed, ok := params["names"].([]string); ok {
		rawNames = typed
	}
	var names []string
	for _, n := range rawNames {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return Err(rid, 4018, "names required")
	}
	path := filepath.Join(dir, "config.yaml")
	cfg, err := config.LoadForSave(path)
	if err != nil {
		return Err(rid, 5035, err.Error())
	}
	view := toolsets.NewView(cfg)
	valid := toolsets.ConfigurableKeys()
	maps.Copy(valid, view.PluginKeys())
	unknown, changed := []string{}, []string{}
	var targets, servers []string
	for _, name := range names {
		switch {
		case strings.Contains(name, ":"):
			servers = append(servers, name)
		case valid[name]:
			targets = append(targets, name)
		default:
			unknown = append(unknown, name)
		}
	}
	if len(servers) > 0 {
		owners := plugins.PortableMCPOwners(dir)
		configured, _ := cfg.M["mcp_servers"].(*pyval.Map)
		for _, target := range servers {
			server, _, _ := strings.Cut(target, ":")
			if plugin := owners[server]; plugin != "" && (configured == nil || configured.M[server] == nil) {
				return Err(rid, 4090, fmt.Sprintf("server '%s' is provided by plugin '%s' and cannot be modified", server, plugin))
			}
		}
	}
	if len(targets) > 0 {
		enabled := view.PlatformTools(cfg, "cli", false)
		for _, name := range targets {
			if action == "disable" {
				delete(enabled, name)
			} else {
				enabled[name] = true
			}
		}
		view.SavePlatformTools(cfg, "cli", enabled)
	}
	missing := toolsets.ApplyMCPToolChange(cfg, servers, action)
	if err = config.SaveConfig(path, cfg); err != nil {
		return Err(rid, 5035, err.Error())
	}
	saved, err := config.Load(path)
	if err != nil {
		return Err(rid, 5035, err.Error())
	}
	enabled := toolsets.NewView(saved).PlatformTools(saved, "cli", false).Sorted()
	for _, name := range names {
		srv, _, isMCP := strings.Cut(name, ":")
		if isMCP && !missing[srv] || !isMCP && valid[name] {
			changed = append(changed, name)
		}
	}
	var info any
	if session != nil {
		// A reset starts a fresh in-memory conversation; the stored session
		// and all of its message records remain intact.
		session.History = []any{}
		details := lazyCreateInfo(session.CWD, session.Model)
		if home.IsProfileShaped(dir) {
			details["profile_name"] = filepath.Base(dir)
		}
		info = details
	}
	return OK(rid, map[string]any{"changed": changed, "enabled_toolsets": enabled,
		"info": info, "missing_servers": toolsets.Set(missing).Sorted(), "reset": session != nil, "unknown": unknown})
}
