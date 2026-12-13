package tools

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/connectors"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/mcpadmin"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func connectionProfileHome(env Env) string {
	if dir := strings.TrimSpace(env.HermesHome); dir != "" {
		return dir
	}
	return home.Dir()
}

func connectionSessionKey(env Env) string {
	if key := strings.TrimSpace(env.SessionKey); key != "" {
		return key
	}
	return strings.TrimSpace(env.TaskID)
}

func connectionOwner(env Env) connectors.Owner {
	if strings.TrimSpace(env.SessionKey) != "" {
		return connectors.Owner{Type: "session", SessionID: env.SessionKey}
	}
	return connectors.Owner{Type: "account"}
}

func connectionContext(env Env) context.Context {
	if env.Context != nil {
		return env.Context
	}
	return context.Background()
}

type connectionClient interface {
	Authorize(bool) error
	Available() bool
	ListConnectors() ([]connectors.ConnectorRow, error)
	Accounts() ([]connectors.Account, error)
	RenameAccount(id, alias string) (connectors.Account, error)
	StartConnections(op string, names []string, reconnect bool, alias, connectionID string) (connectors.ConnectionReply, error)
	AccountStatus(id string) (connectors.Account, error)
}

type connectionClientFactory func(Env) (connectionClient, error)

func defaultConnectionClientFactory(env Env) (connectionClient, error) {
	return connectors.NewClient(connectionContext(env), connectionProfileHome(env), home.DefaultRoot())
}

func managedClientFor(env Env, factory connectionClientFactory) (connectionClient, error) {
	if factory != nil {
		return factory(env)
	}
	client, err := defaultConnectionClientFactory(env)
	if err != nil {
		return nil, err
	}
	if err := client.Authorize(true); err != nil {
		return nil, err
	}
	return client, nil
}

type catalogItem struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// CatalogBackend is the host side of a catalog row. Implementations must keep
// the chosen profile's home for the duration of each install call.
type CatalogBackend interface {
	PluginEntry(env Env, name string) (CatalogPluginEntry, error)
	RefusePlugin(CatalogPluginEntry) error
	InstallPlugin(env Env, name, profile string, force, enable bool, ref string, step func(string)) (CatalogPluginResult, error)
	SkillMeta(env Env, identifier string) (CatalogSkillMeta, error)
	InstallSkill(env Env, identifier, source, profile string, force bool) (CatalogSkillResult, error)
	SaveCredential(profile, key, value string) error
}

type CatalogPluginEntry struct {
	Name, Repo, SHA, Description, Tier, Subdir, RequiresHermes string
	Platforms                                                  []string
	RequiresEnv                                                []string
}

type CatalogPluginResult struct {
	OK            bool
	Error         string
	Enabled       bool
	MissingEnv    []string
	Tools         []string
	ServerErrors  []map[string]any
	Skills        []string
	ActivationRaw map[string]any
}

type CatalogSkillMeta struct {
	Name, Description, Source, Identifier string
}

type CatalogSkillResult struct {
	Name             string
	AlreadyInstalled bool
	UpstreamRepo     string
}

// MCPBackend is the profile-scoped local MCP adapter. It intentionally returns
// the same wire vocabulary as the TUI MCP administration RPCs.
type MCPBackend interface {
	Catalog() ([]mcp.CatalogEntry, error)
	Configured(env Env) ([]string, error)
	RequiredEnv(name string) ([]mcp.EnvVarSpec, error)
	Install(env Env, name string, values map[string]string, enable bool) ([]string, error)
	Enable(env Env, name string) ([]string, error)
	StartOAuth(env Env, name, redirect string) (string, string, error)
	PollOAuth(env Env, name, id string) (status, detail string, tools []string, err error)
	CancelOAuth(env Env, name, id string) error
	Launch(name string) (string, error)
}

func defaultMCPBackend() MCPBackend { return &goMCPBackend{} }

type goMCPBackend struct{}

func (goMCPBackend) Catalog() ([]mcp.CatalogEntry, error) { return mcp.ListCatalog() }
func (goMCPBackend) Configured(env Env) ([]string, error) {
	rows, err := mcpScopeFor(env).List(false)
	if err != nil {
		return nil, err
	}
	servers, _ := rows["servers"].([]any)
	out := make([]string, 0, len(servers))
	for _, raw := range servers {
		if row, ok := raw.(map[string]any); ok {
			if name, _ := row["name"].(string); name != "" {
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

func mcpScopeFor(env Env) mcpadmin.Scope {
	return mcpadmin.Scope{Home: connectionProfileHome(env)}
}

func (goMCPBackend) RequiredEnv(name string) ([]mcp.EnvVarSpec, error) {
	entry, err := mcp.GetCatalogEntry(name)
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return nil, &mcp.CatalogError{Msg: "no catalog entry '" + name + "'"}
	}
	return entry.Auth.Env, nil
}

func (goMCPBackend) Install(env Env, name string, values map[string]string, enable bool) ([]string, error) {
	body := pyval.NewMap()
	body.Set("name", name)
	body.Set("enable", enable)
	vals := pyval.NewMap()
	for key, value := range values {
		vals.Set(key, value)
	}
	body.Set("env", vals)
	out, failure := mcpScopeFor(env).Install(body, nil)
	if failure != nil {
		return nil, failure
	}
	if background, _ := out["background"].(bool); background {
		// Git-bootstrap entries run through the existing CLI worker.
		action, err := (goMCPBackend{}).Launch(name)
		if err != nil {
			return nil, err
		}
		return nil, &mcpInstallStarted{Action: action}
	}
	return probeMCPTools(env, name)
}

type mcpInstallStarted struct{ Action string }

func (e *mcpInstallStarted) Error() string { return "MCP install started: " + e.Action }

func probeMCPTools(env Env, name string) ([]string, error) {
	row, failure := mcpScopeFor(env).Probe(connectionContext(env), name)
	if failure != nil {
		return nil, failure
	}
	if ok, _ := row["ok"].(bool); !ok {
		detail, _ := row["error"].(string)
		if detail == "" {
			detail = "MCP discovery failed"
		}
		return nil, &mcpDiscoveryError{Detail: detail}
	}
	rows, _ := row["tools"].([]any)
	names := make([]string, 0, len(rows))
	for _, raw := range rows {
		if item, ok := raw.(map[string]any); ok {
			toolName, _ := item["name"].(string)
			if toolName != "" {
				names = append(names, mcp.PrefixedToolName(name, toolName))
			}
		}
	}
	sort.Strings(names)
	return names, nil
}

type mcpDiscoveryError struct{ Detail string }

func (e *mcpDiscoveryError) Error() string { return e.Detail }

func (goMCPBackend) Enable(env Env, name string) ([]string, error) {
	body := pyval.NewMap()
	body.Set("enabled", true)
	if _, failure := mcpScopeFor(env).Mutate("enabled", name, body); failure != nil {
		return nil, failure
	}
	return probeMCPTools(env, name)
}

func (goMCPBackend) StartOAuth(env Env, name, redirect string) (string, string, error) {
	flows := &mcpadmin.Flows{}
	out, failure := flows.Start(connectionContext(env), mcpScopeFor(env), name, redirect)
	if failure != nil {
		flows.Close()
		return "", "", failure
	}
	id, _ := out["session_id"].(string)
	link, _ := out["auth_url"].(string)
	goMCPFlows.Store(id, env, name, flows)
	return id, link, nil
}

func (goMCPBackend) PollOAuth(env Env, name, id string) (string, string, []string, error) {
	flows := goMCPFlows.Load(id)
	if flows == nil {
		return "error", "OAuth session not found or expired", nil, nil
	}
	row := flows.RPC(mcpScopeFor(env), "oauth.poll", name, id, nil)
	status, _ := row["status"].(string)
	detail, _ := row["error_message"].(string)
	names := []string{}
	if tools, ok := row["tools"].([]any); ok {
		for _, raw := range tools {
			if tool, ok := raw.(map[string]any); ok {
				toolName, _ := tool["name"].(string)
				if toolName != "" {
					names = append(names, mcp.PrefixedToolName(name, toolName))
				}
			}
		}
	}
	sort.Strings(names)
	if status == "approved" || status == "error" {
		goMCPFlows.Delete(id)
	}
	return status, detail, names, nil
}

func (goMCPBackend) CancelOAuth(_ Env, name, id string) error {
	flows := goMCPFlows.Load(id)
	if flows == nil {
		return nil
	}
	flows.RPC(mcpScopeFor(Env{HermesHome: goMCPFlows.Home(id)}), "oauth.cancel", name, id, nil)
	goMCPFlows.Delete(id)
	return nil
}

func (goMCPBackend) Launch(name string) (string, error) {
	return "", &mcpLaunchError{Name: name}
}

type mcpLaunchError struct{ Name string }

func (e *mcpLaunchError) Error() string {
	return "MCP bootstrap for '" + e.Name + "' requires a local operator"
}

type oauthFlow struct {
	env   Env
	name  string
	flows *mcpadmin.Flows
}

type oauthFlowRegistry struct {
	sync.RWMutex
	rows map[string]*oauthFlow
}

var goMCPFlows = &oauthFlowRegistry{rows: map[string]*oauthFlow{}}

func (r *oauthFlowRegistry) Store(id string, env Env, name string, flows *mcpadmin.Flows) {
	r.Lock()
	defer r.Unlock()
	r.rows[id] = &oauthFlow{env: env, name: name, flows: flows}
}

func (r *oauthFlowRegistry) Load(id string) *mcpadmin.Flows {
	r.RLock()
	defer r.RUnlock()
	if row := r.rows[id]; row != nil {
		return row.flows
	}
	return nil
}

func (r *oauthFlowRegistry) Home(id string) string {
	r.RLock()
	defer r.RUnlock()
	if row := r.rows[id]; row != nil {
		return connectionProfileHome(row.env)
	}
	return ""
}

func (r *oauthFlowRegistry) Delete(id string) {
	r.Lock()
	defer r.Unlock()
	if row := r.rows[id]; row != nil {
		row.flows.Close()
		delete(r.rows, id)
	}
}

type goCatalogBackend struct{}

func pluginCatalogEntry(entry plugins.CatalogEntry) CatalogPluginEntry {
	return CatalogPluginEntry{
		Name: entry.Name, Repo: entry.Repo, SHA: entry.SHA, Description: entry.Description,
		Tier: entry.Tier, Subdir: entry.Subdir, RequiresHermes: entry.RequiresHermes,
		Platforms: append([]string(nil), entry.Platforms...), RequiresEnv: append([]string(nil), entry.Capabilities.RequiresEnv...),
	}
}

func (goCatalogBackend) PluginEntry(env Env, name string) (CatalogPluginEntry, error) {
	entry := plugins.FindCatalogEntryForUser(connectionProfileHome(env), name)
	if entry == nil {
		return CatalogPluginEntry{}, fmt.Errorf("'%s' is not in the Hermes plugin catalog", name)
	}
	return pluginCatalogEntry(*entry), nil
}

func (goCatalogBackend) RefusePlugin(entry CatalogPluginEntry) error {
	if msg := plugins.CatalogPlatformError(plugins.CatalogEntry{Name: entry.Name, Platforms: entry.Platforms}); msg != "" {
		return errors.New(msg)
	}
	return nil
}

func (goCatalogBackend) InstallPlugin(env Env, name, profile string, force, enable bool, ref string, step func(string)) (CatalogPluginResult, error) {
	entry := plugins.FindCatalogEntryForUser(profile, name)
	if entry == nil {
		return CatalogPluginResult{}, fmt.Errorf("'%s' is not in the Hermes plugin catalog", name)
	}
	_, err := plugins.InstallCatalogEntry(connectionContext(env), profile, *entry, plugins.InstallOptions{Force: force, Enable: &enable, Ref: ref})
	if err != nil {
		return CatalogPluginResult{}, err
	}
	activation := plugins.ActivatePluginNow(profile, name)
	live, _ := activation["activation"].(map[string]any)
	return catalogPluginOutcome(CatalogPluginResult{
		OK: true, Enabled: enable, ActivationRaw: map[string]any{"live_now": live},
		MissingEnv: connectionStringSlice(live["missing_dependencies"]),
	}), nil
}

func catalogPluginOutcome(result CatalogPluginResult) CatalogPluginResult {
	live, _ := result.ActivationRaw["live_now"].(map[string]any)
	servers, _ := live["mcp_servers"].([]any)
	for _, raw := range servers {
		server, _ := raw.(map[string]any)
		if connected, _ := server["connected"].(bool); connected {
			tools, _ := server["tools"].([]any)
			for _, tool := range tools {
				if name, ok := tool.(string); ok {
					result.Tools = append(result.Tools, name)
				}
			}
		} else {
			name, _ := server["name"].(string)
			detail, _ := server["error"].(string)
			result.ServerErrors = append(result.ServerErrors, map[string]any{"name": name, "error": detail})
		}
	}
	installed, _ := live["skills"].([]any)
	for _, raw := range installed {
		skill, _ := raw.(map[string]any)
		if name, _ := skill["name"].(string); name != "" {
			result.Skills = append(result.Skills, name)
		}
	}
	sort.Strings(result.Tools)
	sort.Strings(result.Skills)
	return result
}

func connectionStringSlice(v any) []string {
	switch values := v.(type) {
	case []string:
		return append([]string(nil), values...)
	case []any:
		out := make([]string, 0, len(values))
		for _, raw := range values {
			if text, ok := raw.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func (goCatalogBackend) SkillMeta(_ Env, identifier string) (CatalogSkillMeta, error) {
	for _, source := range skills.DefaultSources() {
		if meta := source.Inspect(identifier); meta != nil {
			return CatalogSkillMeta{Name: meta.Name, Description: meta.Description, Source: meta.Source, Identifier: meta.Identifier}, nil
		}
	}
	return CatalogSkillMeta{}, fmt.Errorf("'%s' was not found in the skills hub", identifier)
}

func (goCatalogBackend) InstallSkill(env Env, identifier, source, profile string, force bool) (CatalogSkillResult, error) {
	hub := skills.HubForProfile(profile)
	if before, ok := hub.Lock().Get(identifier); ok && !force {
		return CatalogSkillResult{Name: before.Name, AlreadyInstalled: true}, nil
	}
	// Resolve only through the source that supplied the catalog row. A bare
	// ClawHub slug must never be claimed by GitHub's owner/repo/path adapter.
	var selected skills.SkillSource
	for _, candidate := range skills.DefaultSources() {
		if candidate.SourceID() == source {
			selected = candidate
			break
		}
	}
	if selected == nil {
		return CatalogSkillResult{}, fmt.Errorf("skill source %q is unavailable", source)
	}
	bundle := selected.Fetch(identifier)
	if bundle == nil {
		return CatalogSkillResult{}, fmt.Errorf("the skill was not installed")
	}
	qpath, err := hub.QuarantineBundle(bundle)
	if err != nil {
		return CatalogSkillResult{}, err
	}
	defer hub.DiscardQuarantine(qpath)
	scan := skills.ScanSkill(qpath, bundle.Source, bundle.TrustLevel)
	allowed, reason := skills.ShouldAllowInstall(scan, force)
	if allowed == 0 {
		return CatalogSkillResult{}, errors.New(reason)
	}
	if allowed < 0 {
		return CatalogSkillResult{}, errors.New(reason + "; approve this source before installing")
	}
	prov := skills.BuildScanProvenance(scan, skills.BundleContentHash(bundle), skills.SourceURLForBundle(bundle), true)
	if _, err := hub.InstallFromQuarantine(qpath, bundle.Name, "", bundle, scan, prov); err != nil {
		return CatalogSkillResult{}, err
	}
	return CatalogSkillResult{Name: bundle.Name}, nil
}

func (goCatalogBackend) SaveCredential(profile, key, value string) error {
	if err := config.ValidateEnvName(key); err != nil {
		return err
	}
	return dotenv.Save(filepath.Join(profile, ".env"), key, value)
}

func profileLabel(dir string) string {
	dir = filepath.Clean(dir)
	if filepath.Base(filepath.Dir(dir)) == "profiles" {
		return filepath.Base(dir)
	}
	return "default"
}

func resolveCatalogProfile(env Env, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == profileLabel(connectionProfileHome(env)) || name == "default" && profileLabel(connectionProfileHome(env)) == "default" {
		return connectionProfileHome(env), nil
	}
	root := home.DefaultRoot()
	if home.IsProfileShaped(connectionProfileHome(env)) {
		root = filepath.Dir(filepath.Dir(connectionProfileHome(env)))
	}
	dir := filepath.Join(root, "profiles", name)
	if !home.NamedProfileIsLive(dir) {
		return "", &catalogProfileError{Name: name}
	}
	return dir, nil
}

type catalogProfileError struct{ Name string }

func (e *catalogProfileError) Error() string {
	return "Profile '" + e.Name + "' does not exist. Create it with: hermes profile create " + e.Name
}

func sortedConnectionNames(names []string) []string {
	out := append([]string(nil), names...)
	sort.Strings(out)
	return out
}
