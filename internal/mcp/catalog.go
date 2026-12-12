package mcp

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const catalogManifestVersion = 1

var (
	envVarNameRe      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	catalogNameRe     = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	envRefRe          = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	connectorSlugRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	appLabelRe        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._+-]{0,79}$`)
	gitSHARefRe       = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	manifestOAuthKeys = map[string]bool{
		"client_id": true, "client_secret": true, "redirect_host": true,
		"redirect_port": true, "scope": true,
	}
)

// CatalogError is official CatalogError.
type CatalogError struct {
	Msg          string
	FailureClass string
}

func (e *CatalogError) Error() string { return e.Msg }

func catalogErr(msg string, failureClass ...string) error {
	fc := "config_invalid"
	if len(failureClass) > 0 && failureClass[0] != "" {
		fc = failureClass[0]
	}
	return &CatalogError{Msg: msg, FailureClass: fc}
}

// EnvVarSpec is official EnvVarSpec.
type EnvVarSpec struct {
	Name     string
	Prompt   string
	Required bool
	Secret   bool
	Default  string
}

// AuthSpec is official AuthSpec.
type AuthSpec struct {
	Type     string
	Env      []EnvVarSpec
	Provider string
	Scopes   []string
	EnvVar   string
	OAuth    map[string]any
}

// TransportSpec is official TransportSpec.
type TransportSpec struct {
	Type    string
	Command string
	Args    []string
	URL     string
	Version string
	Env     map[string]string
}

// InstallSpec is official InstallSpec (git only).
type InstallSpec struct {
	Type      string
	URL       string
	Ref       string
	Bootstrap []string
}

// ToolsSpec is official ToolsSpec.
type ToolsSpec struct {
	DefaultEnabled  []string // nil = absent
	DefaultExcluded []string
	HasEnabled      bool
	HasExcluded     bool
}

// SuggestSpec is official SuggestSpec.
type SuggestSpec struct {
	Keywords     []string
	Hosts        []string
	Applications []string
	Examples     []string
	RequiresApp  bool
}

// CatalogEntry is official CatalogEntry.
type CatalogEntry struct {
	Name          string
	Description   string
	Source        string
	Transport     TransportSpec
	Auth          AuthSpec
	ConnectorSlug string
	Tools         ToolsSpec
	Install       *InstallSpec
	PostInstall   string
	Suggest       *SuggestSpec
	ManifestPath  string
}

// CatalogDiagnostic is one skipped-manifest note from ListCatalog.
type CatalogDiagnostic struct {
	Name    string
	Kind    string // future_manifest | invalid
	Message string
}

//go:embed catalog_v0236.json
var embeddedCatalog []byte

var catalogMu sync.Mutex
var lastCatalogDiagnostics []CatalogDiagnostic

// CatalogDiagnostics returns diagnostics from the most recent ListCatalog call.
func CatalogDiagnostics() []CatalogDiagnostic {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	return append([]CatalogDiagnostic(nil), lastCatalogDiagnostics...)
}

// OptionalMCPsDir is official get_optional_mcps_dir (HERMES_OPTIONAL_MCPS override).
func OptionalMCPsDir() string {
	if v := strings.TrimSpace(os.Getenv("HERMES_OPTIONAL_MCPS")); v != "" {
		return v
	}
	// Empty selects the packaged v0.23.6 manifests in ListCatalog.
	return ""
}

// ListCatalog returns valid entries sorted by name.
func ListCatalog() ([]CatalogEntry, error) {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	root := OptionalMCPsDir()
	lastCatalogDiagnostics = nil
	if root == "" {
		var manifests map[string]string
		if err := json.Unmarshal(embeddedCatalog, &manifests); err != nil {
			return nil, err
		}
		out := make([]CatalogEntry, 0, len(manifests))
		for name, raw := range manifests {
			entry, err := parseManifestBytes("optional-mcps/"+name+"/manifest.yaml", []byte(raw))
			if err != nil {
				lastCatalogDiagnostics = append(lastCatalogDiagnostics, CatalogDiagnostic{Name: name, Kind: "invalid", Message: err.Error()})
				continue
			}
			out = append(out, entry)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out, nil
	}
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return nil, nil
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []CatalogEntry
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		manifest := filepath.Join(root, e.Name(), "manifest.yaml")
		if fi, err := os.Stat(manifest); err != nil || fi.IsDir() {
			continue
		}
		entry, err := ParseManifest(manifest)
		if err != nil {
			msg := err.Error()
			kind := "invalid"
			if strings.Contains(msg, "manifest_version") && strings.Contains(msg, "unsupported") {
				kind = "future_manifest"
			}
			lastCatalogDiagnostics = append(lastCatalogDiagnostics, CatalogDiagnostic{Name: e.Name(), Kind: kind, Message: msg})
			continue
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// GetCatalogEntry looks up by name; official/<name> prefix accepted.
func GetCatalogEntry(name string) (*CatalogEntry, error) {
	name = strings.TrimPrefix(name, "official/")
	entries, err := ListCatalog()
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if entries[i].Name == name {
			e := entries[i]
			return &e, nil
		}
	}
	return nil, nil
}

// ParseManifest reads and validates one manifest.yaml.
func ParseManifest(path string) (CatalogEntry, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return CatalogEntry{}, catalogErr(fmt.Sprintf("failed to read %s: %v", path, err))
	}
	return parseManifestBytes(path, b)
}

func parseManifestBytes(path string, b []byte) (CatalogEntry, error) {
	var data map[string]any
	if err := yaml.Unmarshal(b, &data); err != nil {
		return CatalogEntry{}, catalogErr(fmt.Sprintf("failed to read %s: %v", path, err))
	}
	if data == nil {
		data = map[string]any{}
	}
	return parseManifestMap(path, data)
}

func parseManifestMap(path string, data map[string]any) (CatalogEntry, error) {
	mv := data["manifest_version"]
	if !manifestVersionOK(mv) {
		return CatalogEntry{}, catalogErr(fmt.Sprintf("%s: manifest_version %v unsupported (this Hermes understands version %d)", path, mv, catalogManifestVersion))
	}
	name, _ := data["name"].(string)
	if name == "" || !catalogNameRe.MatchString(name) {
		return CatalogEntry{}, catalogErr(fmt.Sprintf("%s: invalid or missing 'name'", path))
	}
	description := strings.TrimSpace(fmt.Sprint(data["description"]))
	if description == "" || data["description"] == nil {
		return CatalogEntry{}, catalogErr(fmt.Sprintf("%s: 'description' required", path))
	}
	transport, err := parseTransport(path, data["transport"])
	if err != nil {
		return CatalogEntry{}, err
	}
	auth, err := parseAuth(path, data["auth"], name, transport.Type == "http")
	if err != nil {
		return CatalogEntry{}, err
	}
	tools, err := parseTools(path, data["tools"])
	if err != nil {
		return CatalogEntry{}, err
	}
	suggest, err := parseSuggest(path, data["suggest"])
	if err != nil {
		return CatalogEntry{}, err
	}
	slug, err := parseConnectorSlug(path, data["connector_slug"])
	if err != nil {
		return CatalogEntry{}, err
	}
	install, err := parseInstall(path, data["install"])
	if err != nil {
		return CatalogEntry{}, err
	}
	source := ""
	if data["source"] != nil {
		source = strings.TrimSpace(fmt.Sprint(data["source"]))
	}
	post := ""
	if data["post_install"] != nil {
		post = fmt.Sprint(data["post_install"])
	}
	return CatalogEntry{
		Name: name, Description: description, Source: source,
		Transport: transport, Auth: auth, ConnectorSlug: slug, Tools: tools,
		Install: install, PostInstall: post, Suggest: suggest, ManifestPath: path,
	}, nil
}

func manifestVersionOK(v any) bool {
	switch t := v.(type) {
	case int:
		return t == catalogManifestVersion
	case int64:
		return t == catalogManifestVersion
	case float64:
		return t == float64(catalogManifestVersion)
	default:
		return false
	}
}

func requireMapping(path, key string, raw any) (map[string]any, error) {
	if raw == nil {
		return map[string]any{}, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, catalogErr(fmt.Sprintf("%s: '%s' must be a mapping", path, key))
	}
	return m, nil
}

func requireList(path, field string, raw any) ([]any, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, catalogErr(fmt.Sprintf("%s: %s must be a list", path, field))
	}
	return list, nil
}

func requireStrList(path, field string, raw any, nonEmpty bool) ([]string, error) {
	list, err := requireList(path, field, raw)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok || (nonEmpty && strings.TrimSpace(s) == "") {
			kind := "strings"
			if nonEmpty {
				kind = "non-empty strings"
			}
			return nil, catalogErr(fmt.Sprintf("%s: %s must be a list of %s", path, field, kind))
		}
		out = append(out, s)
	}
	return out, nil
}

func parseTransport(path string, raw any) (TransportSpec, error) {
	tr, err := requireMapping(path, "transport", raw)
	if err != nil {
		return TransportSpec{}, err
	}
	if raw == nil {
		tr = map[string]any{}
	}
	tType, _ := tr["type"].(string)
	if tType != "stdio" && tType != "http" {
		return TransportSpec{}, catalogErr(fmt.Sprintf("%s: transport.type must be 'stdio' or 'http'", path))
	}
	argsRaw, err := requireList(path, "transport.args", tr["args"])
	if err != nil {
		return TransportSpec{}, err
	}
	args := make([]string, 0, len(argsRaw))
	for _, a := range argsRaw {
		args = append(args, fmt.Sprint(a))
	}
	env := map[string]string{}
	if ev, ok := tr["env"]; ok && ev != nil {
		em, ok := ev.(map[string]any)
		if !ok {
			return TransportSpec{}, catalogErr(fmt.Sprintf("%s: transport.env must be a mapping of string to string", path))
		}
		for k, v := range em {
			vs, ok := v.(string)
			if !ok {
				return TransportSpec{}, catalogErr(fmt.Sprintf("%s: transport.env must be a mapping of string to string", path))
			}
			env[k] = vs
		}
	}
	cmd, _ := tr["command"].(string)
	url, _ := tr["url"].(string)
	ver, _ := tr["version"].(string)
	t := TransportSpec{Type: tType, Command: cmd, Args: args, URL: url, Version: ver, Env: env}
	if tType == "stdio" && t.Command == "" {
		return TransportSpec{}, catalogErr(fmt.Sprintf("%s: stdio transport requires 'command'", path))
	}
	if tType == "http" && t.URL == "" {
		return TransportSpec{}, catalogErr(fmt.Sprintf("%s: http transport requires 'url'", path))
	}
	return t, nil
}

func parseEnvSpec(raw any) (EnvVarSpec, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return EnvVarSpec{}, catalogErr(fmt.Sprintf("env entry must be a mapping, got %T", raw))
	}
	name, _ := m["name"].(string)
	if name == "" || !envVarNameRe.MatchString(name) {
		return EnvVarSpec{}, catalogErr(fmt.Sprintf("invalid env var name: %q", name))
	}
	prompt, _ := m["prompt"].(string)
	if prompt == "" {
		prompt = name
	}
	required := true
	if v, ok := m["required"]; ok {
		required = ParseBoolish(v, true)
	}
	secret := true
	if v, ok := m["secret"]; ok {
		secret = ParseBoolish(v, true)
	}
	def := ""
	if v, ok := m["default"]; ok && v != nil {
		def = fmt.Sprint(v)
	}
	return EnvVarSpec{Name: name, Prompt: prompt, Required: required, Secret: secret, Default: def}, nil
}

func parseAuth(path string, raw any, name string, http bool) (AuthSpec, error) {
	if raw == nil {
		raw = map[string]any{"type": "none"}
	}
	ar, err := requireMapping(path, "auth", raw)
	if err != nil {
		return AuthSpec{}, err
	}
	aType, _ := ar["type"].(string)
	if aType == "" {
		aType = "none"
	}
	if aType != "api_key" && aType != "oauth" && aType != "none" {
		return AuthSpec{}, catalogErr(fmt.Sprintf("%s: auth.type must be 'api_key'|'oauth'|'none'", path))
	}
	envListRaw, err := requireList(path, "auth.env", ar["env"])
	if err != nil {
		return AuthSpec{}, err
	}
	var envList []EnvVarSpec
	for _, e := range envListRaw {
		spec, err := parseEnvSpec(e)
		if err != nil {
			return AuthSpec{}, err
		}
		envList = append(envList, spec)
	}
	if http && aType == "api_key" {
		requiredKey := EnvKeyForServer(name)
		found := false
		for _, s := range envList {
			if s.Name == requiredKey {
				found = true
				break
			}
		}
		if !found {
			return AuthSpec{}, catalogErr(fmt.Sprintf("%s: http + api_key auth requires auth.env to declare '%s' (the key the Authorization header references)", path, requiredKey))
		}
	}
	oauthRaw := ar["oauth"]
	if oauthRaw == nil {
		oauthRaw = map[string]any{}
	}
	if oauthMap, ok := oauthRaw.(map[string]any); ok && len(oauthMap) > 0 && aType != "oauth" {
		return AuthSpec{}, catalogErr(fmt.Sprintf("%s: auth.oauth is only valid with auth.type 'oauth'", path))
	}
	oauth, err := requireMapping(path, "auth.oauth", oauthRaw)
	if err != nil {
		return AuthSpec{}, err
	}
	var unknown []string
	for k, v := range oauth {
		if !manifestOAuthKeys[k] {
			unknown = append(unknown, k)
		}
		switch v.(type) {
		case string, int, int64, float64:
			// ok (bool excluded by float/int check — bool is not string/int in YAML usually)
		default:
			if _, ok := v.(bool); ok {
				return AuthSpec{}, catalogErr(fmt.Sprintf("%s: auth.oauth allows string/int values for %v only", path, sortedKeys(manifestOAuthKeys)))
			}
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		return AuthSpec{}, catalogErr(fmt.Sprintf("%s: auth.oauth allows string/int values for %v only (unknown: %v)", path, sortedKeys(manifestOAuthKeys), unknown))
	}
	declared := map[string]bool{}
	for _, s := range envList {
		declared[s.Name] = true
	}
	var undeclared []string
	for _, v := range oauth {
		s, ok := v.(string)
		if !ok {
			continue
		}
		for _, ref := range envRefRe.FindAllStringSubmatch(s, -1) {
			if !declared[ref[1]] {
				undeclared = append(undeclared, ref[1])
			}
		}
	}
	sort.Strings(undeclared)
	undeclared = uniq(undeclared)
	if len(undeclared) > 0 {
		return AuthSpec{}, catalogErr(fmt.Sprintf("%s: auth.oauth references env vars not declared in auth.env: %v", path, undeclared))
	}
	provider, _ := ar["provider"].(string)
	envVar, _ := ar["env_var"].(string)
	scopes := []string{}
	if sl, err := requireStrList(path, "auth.scopes", ar["scopes"], false); err == nil {
		scopes = sl
	} else if ar["scopes"] != nil {
		// scopes not strictly required as str list in official for all cases — keep empty on bad
		scopes = nil
	}
	oauthOut := map[string]any{}
	for k, v := range oauth {
		oauthOut[k] = v
	}
	return AuthSpec{Type: aType, Env: envList, Provider: provider, Scopes: scopes, EnvVar: envVar, OAuth: oauthOut}, nil
}

func parseTools(path string, raw any) (ToolsSpec, error) {
	if raw == nil {
		return ToolsSpec{}, nil
	}
	tr, err := requireMapping(path, "tools", raw)
	if err != nil {
		return ToolsSpec{}, err
	}
	var ts ToolsSpec
	if v, ok := tr["default_enabled"]; ok && v != nil {
		list, err := requireStrList(path, "tools.default_enabled", v, false)
		if err != nil {
			return ToolsSpec{}, err
		}
		ts.DefaultEnabled = list
		ts.HasEnabled = true
	}
	if v, ok := tr["default_excluded"]; ok && v != nil {
		list, err := requireStrList(path, "tools.default_excluded", v, false)
		if err != nil {
			return ToolsSpec{}, err
		}
		ts.DefaultExcluded = list
		ts.HasExcluded = true
	}
	if ts.HasEnabled && ts.HasExcluded {
		return ToolsSpec{}, catalogErr(fmt.Sprintf("%s: tools.default_enabled and tools.default_excluded are mutually exclusive", path))
	}
	return ts, nil
}

func parseSuggest(path string, raw any) (*SuggestSpec, error) {
	if raw == nil {
		return nil, nil
	}
	sr, err := requireMapping(path, "suggest", raw)
	if err != nil {
		return nil, err
	}
	kw, err := requireStrList(path, "suggest.keywords", sr["keywords"], true)
	if err != nil {
		if sr["keywords"] == nil {
			kw = nil
		} else {
			return nil, err
		}
	}
	hosts, err := requireStrList(path, "suggest.hosts", sr["hosts"], true)
	if err != nil {
		if sr["hosts"] == nil {
			hosts = nil
		} else {
			return nil, err
		}
	}
	apps, err := validateApplications(sr["applications"])
	if err != nil {
		return nil, catalogErr(fmt.Sprintf("%s: %v", path, err))
	}
	examples, err := requireStrList(path, "suggest.examples", sr["examples"], true)
	if err != nil {
		if sr["examples"] == nil {
			examples = nil
		} else {
			return nil, err
		}
	}
	if len(examples) > 6 {
		return nil, catalogErr(fmt.Sprintf("%s: suggest.examples allows at most 6 single-line examples of 240 characters", path))
	}
	for _, e := range examples {
		if len(e) > 240 || !isPrintable(e) {
			return nil, catalogErr(fmt.Sprintf("%s: suggest.examples allows at most 6 single-line examples of 240 characters", path))
		}
	}
	requiresApp := false
	if v, ok := sr["requires_app"]; ok {
		b, ok := v.(bool)
		if !ok {
			return nil, catalogErr(fmt.Sprintf("%s: suggest.requires_app must be a boolean, with applications when true", path))
		}
		requiresApp = b
	}
	if requiresApp && len(apps) == 0 {
		return nil, catalogErr(fmt.Sprintf("%s: suggest.requires_app must be a boolean, with applications when true", path))
	}
	if len(kw) == 0 && len(hosts) == 0 && len(apps) == 0 {
		return nil, catalogErr(fmt.Sprintf("%s: 'suggest' requires at least one keyword, host or application", path))
	}
	outKW := make([]string, len(kw))
	for i, k := range kw {
		outKW[i] = strings.ToLower(strings.TrimSpace(k))
	}
	outHosts := make([]string, len(hosts))
	for i, h := range hosts {
		outHosts[i] = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(h)), ".")
	}
	return &SuggestSpec{Keywords: outKW, Hosts: outHosts, Applications: apps, Examples: examples, RequiresApp: requiresApp}, nil
}

func validateApplications(labels any) ([]string, error) {
	if labels == nil {
		return nil, nil
	}
	list, ok := labels.([]any)
	if !ok || len(list) > 16 {
		return nil, fmt.Errorf("suggest.applications must be a list of at most 16 app labels")
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		label, ok := item.(string)
		if !ok || !appLabelRe.MatchString(label) || label != strings.TrimSpace(label) ||
			strings.Contains(label, "..") || strings.Contains(label, " --") {
			return nil, fmt.Errorf("suggest.applications must contain safe app labels (1–80 characters)")
		}
		out = append(out, label)
	}
	return out, nil
}

func parseConnectorSlug(path string, value any) (string, error) {
	if value == nil {
		return "", nil
	}
	s, ok := value.(string)
	if !ok || !connectorSlugRe.MatchString(s) {
		return "", catalogErr(fmt.Sprintf("%s: connector_slug must be a hosted connector slug", path))
	}
	return s, nil
}

func parseInstall(path string, raw any) (*InstallSpec, error) {
	if raw == nil {
		return nil, nil
	}
	ir, err := requireMapping(path, "install", raw)
	if err != nil {
		return nil, err
	}
	iType, _ := ir["type"].(string)
	if iType != "git" {
		return nil, catalogErr(fmt.Sprintf("%s: install.type must be 'git' (got %q)", path, iType))
	}
	url, _ := ir["url"].(string)
	ref, _ := ir["ref"].(string)
	if url == "" || ref == "" {
		return nil, catalogErr(fmt.Sprintf("%s: install.url and install.ref are required", path))
	}
	bootRaw, err := requireList(path, "install.bootstrap", ir["bootstrap"])
	if err != nil {
		return nil, err
	}
	boot := make([]string, 0, len(bootRaw))
	for _, c := range bootRaw {
		boot = append(boot, fmt.Sprint(c))
	}
	return &InstallSpec{Type: iType, URL: url, Ref: ref, Bootstrap: boot}, nil
}

// EnvKeyForServer is official _env_key_for_server.
func EnvKeyForServer(name string) string {
	re := regexp.MustCompile(`[^A-Za-z0-9_]`)
	suffix := strings.Trim(re.ReplaceAllString(strings.ToUpper(name), "_"), "_")
	return "MCP_" + suffix + "_API_KEY"
}

// BearerAuthHeaders is official _bearer_auth_headers.
func BearerAuthHeaders(name string) map[string]string {
	return map[string]string{"Authorization": fmt.Sprintf("Bearer ${%s}", EnvKeyForServer(name))}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func isPrintable(s string) bool {
	for _, r := range s {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

// InstalledServersMap returns mcp_servers entries as name → raw map.
func InstalledServersMap() (map[string]*pyval.Map, error) {
	_, servers, err := LoadMCPServersMap()
	if err != nil {
		return nil, err
	}
	out := map[string]*pyval.Map{}
	for _, k := range servers.Keys {
		if m, ok := LookupServer(servers, k); ok {
			out[k] = m
		}
	}
	return out, nil
}

// IsInstalled reports whether name is in mcp_servers.
func IsInstalled(name string) bool {
	m, err := InstalledServersMap()
	return err == nil && m[name] != nil
}

// IsCatalogEnabled reports whether an installed server is enabled.
func IsCatalogEnabled(name string) bool {
	m, err := InstalledServersMap()
	if err != nil || m[name] == nil {
		return false
	}
	return ServerEnabled(serverFromMap(name, m[name]))
}

const installDirVar = "${INSTALL_DIR}"

func expandInstallDir(value string, installDir string) (string, error) {
	if !strings.Contains(value, installDirVar) {
		return value, nil
	}
	if installDir == "" {
		return "", catalogErr(fmt.Sprintf("manifest references %s but no install block exists", installDirVar))
	}
	return strings.ReplaceAll(value, installDirVar, installDir), nil
}

// BuildServerConfig is official _build_server_config.
func BuildServerConfig(entry CatalogEntry, installDir string) (*pyval.Map, error) {
	cfg := pyval.NewMap()
	t := entry.Transport
	if t.Type == "stdio" {
		cmd, err := expandInstallDir(t.Command, installDir)
		if err != nil {
			return nil, err
		}
		cfg.Set("command", cmd)
		if len(t.Args) > 0 {
			aa := make([]any, len(t.Args))
			for i, a := range t.Args {
				aa[i], err = expandInstallDir(a, installDir)
				if err != nil {
					return nil, err
				}
			}
			cfg.Set("args", aa)
		}
		if len(t.Env) > 0 {
			em := pyval.NewMap()
			for k, v := range t.Env {
				em.Set(k, v)
			}
			cfg.Set("env", em)
		}
	} else if t.Type == "http" {
		cfg.Set("url", t.URL)
		if entry.Auth.Type == "oauth" {
			cfg.Set("auth", "oauth")
			if len(entry.Auth.OAuth) > 0 {
				om := pyval.NewMap()
				for k, v := range entry.Auth.OAuth {
					om.Set(k, v)
				}
				cfg.Set("oauth", om)
			}
		} else if entry.Auth.Type == "api_key" {
			hm := pyval.NewMap()
			for k, v := range BearerAuthHeaders(entry.Name) {
				hm.Set(k, v)
			}
			cfg.Set("headers", hm)
		}
	}
	return cfg, nil
}

func mcpInstallRoot() (string, error) {
	root := filepath.Join(home.Dir(), "mcp-installs")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	return root, nil
}

// DoGitInstall clones entry.install into ~/.hermes/mcp-installs/<name>.
// Tests should use file:// URLs under the throwaway tmp (no public network).
func DoGitInstall(entry CatalogEntry, say func(string)) (string, error) {
	if entry.Install == nil || entry.Install.Type != "git" {
		return "", catalogErr("no git install block")
	}
	install := entry.Install
	root, err := mcpInstallRoot()
	if err != nil {
		return "", err
	}
	dest := filepath.Join(root, entry.Name)
	git, err := exec.LookPath("git")
	if err != nil {
		return "", catalogErr("git is required to install this MCP but was not found on PATH", "git_missing")
	}
	if _, err := os.Stat(dest); err == nil {
		if say != nil {
			say(fmt.Sprintf("  Removing existing install at %s", dest))
		}
		_ = os.RemoveAll(dest)
	}
	if say != nil {
		say(fmt.Sprintf("  Cloning %s (%s) → %s", install.URL, install.Ref, dest))
	}
	isSHA := gitSHARefRe.MatchString(install.Ref)
	env := append([]string{}, os.Environ()...)
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=echo", "GCM_INTERACTIVE=never")
	run := func(args ...string) error {
		cmd := exec.Command(git, args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			if say != nil && len(out) > 0 {
				say(strings.TrimSpace(string(out)))
			}
			return err
		}
		return nil
	}
	if !isSHA {
		if err := run("clone", "--depth", "1", "--branch", install.Ref, install.URL, dest); err != nil {
			_ = os.RemoveAll(dest)
			isSHA = true
		}
	}
	if isSHA {
		if err := run("clone", install.URL, dest); err != nil {
			return "", catalogErr(fmt.Sprintf("git clone failed for %s", install.URL), "clone_failed")
		}
		if err := run("-C", dest, "checkout", install.Ref); err != nil {
			return "", catalogErr(fmt.Sprintf("git checkout %s failed", install.Ref), "clone_failed")
		}
	}
	for _, c := range install.Bootstrap {
		cmd := exec.Command("sh", "-c", c)
		cmd.Dir = dest
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", catalogErr(fmt.Sprintf("bootstrap failed: %v\n%s", err, out), "bootstrap_failed")
		}
	}
	return dest, nil
}

func readPriorToolList(name, key string) ([]string, bool) {
	m, err := InstalledServersMap()
	if err != nil || m[name] == nil {
		return nil, false
	}
	raw, ok := m[name].Get("tools")
	if !ok || raw == nil {
		return nil, false
	}
	tm, ok := raw.(*pyval.Map)
	if !ok {
		return nil, false
	}
	v, ok := tm.Get(key)
	if !ok || v == nil {
		return nil, false
	}
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	case []string:
		return append([]string(nil), t...), true
	default:
		return nil, false
	}
}

func writeToolsFilter(name, mode string, values []string, clear bool) error {
	user, servers, err := LoadMCPServersMap()
	if err != nil {
		return err
	}
	entry, ok := LookupServer(servers, name)
	if !ok {
		entry = pyval.NewMap()
	}
	if clear {
		entry.Delete("tools")
	} else {
		tools := pyval.NewMap()
		if raw, ok := entry.Get("tools"); ok {
			if tm, ok := raw.(*pyval.Map); ok && tm != nil {
				tools = tm
			}
		}
		aa := make([]any, len(values))
		for i, n := range values {
			aa[i] = n
		}
		tools.Set(mode, aa)
		other := "exclude"
		if mode == "exclude" {
			other = "include"
		}
		tools.Delete(other)
		entry.Set("tools", tools)
	}
	servers.Set(name, entry)
	user.Set("mcp_servers", servers)
	return config.SaveConfig(home.ConfigPath(), user)
}

func probeTools(name string) ([]Tool, error) {
	user, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return nil, err
	}
	var srv Server
	found := false
	for _, s := range ServersFromUserConfig(user) {
		if s.Name == name {
			srv = s
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("server not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	sess, err := Connect(ctx, srv, os.Getenv)
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	return sess.Tools, nil
}

// CatalogPrompts carries local terminal hooks without coupling the MCP client to CLI rendering.
type CatalogPrompts struct {
	Credential func(EnvVarSpec) (string, error)
	Select     func(string, []Tool, []bool) bool
}

// InstallEntry installs a verified catalog definition with an optional interactive checklist.
func InstallEntry(entry CatalogEntry, enable bool, preloadedEnv map[string]string, say func(string, string), stdinIsTTY bool, hooks ...CatalogPrompts) error {
	var prompts CatalogPrompts
	if stdinIsTTY && len(hooks) > 0 {
		prompts = hooks[0]
	}
	if say == nil {
		say = func(string, string) {}
	}
	say("", "blank")
	say(fmt.Sprintf("  Installing MCP '%s'", entry.Name), "cyan")
	if entry.Description != "" {
		say(fmt.Sprintf("  %s", entry.Description), "dim")
	}
	if entry.Source != "" {
		say(fmt.Sprintf("  Source: %s", entry.Source), "dim")
	}
	say("", "blank")

	var installDir string
	if entry.Install != nil {
		d, err := DoGitInstall(entry, func(m string) { say(m, "dim") })
		if err != nil {
			return err
		}
		installDir = d
	}

	envValues := map[string]string{}
	if len(entry.Auth.Env) > 0 {
		say("", "blank")
		say("  Configure credentials:", "cyan")
		var err error
		envValues, err = promptEnvVars(entry.Auth.Env, preloadedEnv, say, prompts)
		if err != nil {
			return err
		}
	}
	if entry.Auth.Type == "oauth" && entry.Auth.Provider != "" {
		say(fmt.Sprintf("  This MCP uses %s OAuth. Run `hermes auth %s` if you have not already authenticated.", entry.Auth.Provider, entry.Auth.Provider), "yellow")
	} else if entry.Auth.Type == "oauth" {
		client := "native OAuth 2.1"
		if _, ok := entry.Auth.OAuth["client_id"]; ok {
			client = "your pre-registered OAuth client"
		}
		say(fmt.Sprintf("  This MCP uses %s; tokens will be acquired on first connection (browser flow).", client), "dim")
	}

	priorInclude, hasInclude := readPriorToolList(entry.Name, "include")
	priorExclude, hasExclude := readPriorToolList(entry.Name, "exclude")

	serverCfg, err := BuildServerConfig(entry, installDir)
	if err != nil {
		return err
	}
	for _, spec := range entry.Auth.Env {
		if !spec.Secret {
			if v, ok := envValues[spec.Name]; ok {
				InlineNonSecret(serverCfg, spec.Name, v)
			}
		}
	}
	serverCfg.Set("enabled", enable)

	ok, issues := SaveMCPServer(entry.Name, serverCfg)
	if !ok {
		for _, iss := range issues {
			say(fmt.Sprintf("  ⚠ %s", iss), "yellow")
		}
		say(fmt.Sprintf("  ⚠ Server '%s' was NOT saved due to suspicious configuration.", entry.Name), "yellow")
		return catalogErr(fmt.Sprintf("catalog entry '%s' rejected: suspicious command/args configuration", entry.Name), "config_rejected")
	}

	if err := applyToolSelection(entry, priorInclude, hasInclude, priorExclude, hasExclude, say, stdinIsTTY, prompts); err != nil {
		return err
	}

	say("", "blank")
	en := "disabled"
	if enable {
		en = "enabled"
	}
	say(fmt.Sprintf("  ✓ Installed '%s' (%s). Start a new Hermes session to load its tools.", entry.Name, en), "green")
	if entry.PostInstall != "" {
		say("", "blank")
		for _, line := range strings.Split(strings.TrimSpace(entry.PostInstall), "\n") {
			say(fmt.Sprintf("  %s", line), "dim")
		}
	}
	say("", "blank")
	return nil
}

func promptEnvVars(specs []EnvVarSpec, preloaded map[string]string, say func(string, string), prompts CatalogPrompts) (map[string]string, error) {
	if preloaded == nil {
		preloaded = map[string]string{}
	}
	collected := map[string]string{}
	for _, spec := range specs {
		if pre := preloaded[spec.Name]; pre != "" {
			collected[spec.Name] = pre
			continue
		}
		if spec.Secret {
			if existing, ok := config.GetEnvValue(spec.Name); ok && existing != "" {
				say(fmt.Sprintf("  ✓ %s already set in .env", spec.Name), "green")
				collected[spec.Name] = existing
				continue
			}
		}
		if prompts.Credential != nil {
			value, e := prompts.Credential(spec)
			if e != nil {
				return nil, e
			}
			if value != "" {
				collected[spec.Name] = value
				continue
			}
		}
		if spec.Default != "" && !spec.Required {
			collected[spec.Name] = spec.Default
			continue
		}
		if spec.Required {
			return nil, catalogErr(fmt.Sprintf("%s is required but no value was provided", spec.Name), "missing_credentials")
		}
	}
	for name, val := range collected {
		for _, spec := range specs {
			if spec.Name == name && spec.Secret {
				if err := config.SaveEnvValue(name, val); err != nil {
					return nil, catalogErr("could not save " + name)
				}
			}
		}
	}
	return collected, nil
}

func InlineNonSecret(obj any, name, value string) {
	switch t := obj.(type) {
	case *pyval.Map:
		for _, k := range append([]string(nil), t.Keys...) {
			v, _ := t.Get(k)
			switch x := v.(type) {
			case string:
				t.Set(k, strings.ReplaceAll(x, "${"+name+"}", value))
			case *pyval.Map:
				InlineNonSecret(x, name, value)
			case []any:
				for i, item := range x {
					if s, ok := item.(string); ok {
						x[i] = strings.ReplaceAll(s, "${"+name+"}", value)
					} else {
						InlineNonSecret(item, name, value)
					}
				}
				t.Set(k, x)
			}
		}
	}
}

func applyToolSelection(entry CatalogEntry, priorInclude []string, hasInclude bool, priorExclude []string, hasExclude bool, say func(string, string), stdinIsTTY bool, prompts CatalogPrompts) error {
	say("", "blank")
	name := entry.Name
	configureHint := fmt.Sprintf("`hermes mcp configure %s`", name)

	if entry.Tools.HasExcluded && !hasInclude {
		editHint := fmt.Sprintf("Edit mcp_servers.%s.tools.exclude in config.yaml or run %s to change.", name, configureHint)
		if hasExclude {
			if err := writeToolsFilter(name, "exclude", priorExclude, false); err != nil {
				return err
			}
			say(fmt.Sprintf("  Kept your existing exclude list (%d entries). %s", len(priorExclude), editHint), "green")
			return nil
		}
		if err := writeToolsFilter(name, "exclude", entry.Tools.DefaultExcluded, false); err != nil {
			return err
		}
		say(fmt.Sprintf("  Applied manifest exclude list (%d entries); everything else stays enabled. %s", len(entry.Tools.DefaultExcluded), editHint), "green")
		return nil
	}

	say(fmt.Sprintf("  Probing '%s' for available tools...", name), "cyan")
	tools, err := probeTools(name)
	probed := make([]string, len(tools))
	for i, t := range tools {
		probed[i] = t.Name
	}
	if err != nil {
		refineHint := fmt.Sprintf("Run %s after the server is reachable to refine.", configureHint)
		var msg string
		if hasInclude {
			_ = writeToolsFilter(name, "include", priorInclude, false)
			msg = fmt.Sprintf("Kept your previous tool selection (%d tools). %s", len(priorInclude), refineHint)
		} else if hasExclude {
			_ = writeToolsFilter(name, "exclude", priorExclude, false)
			msg = fmt.Sprintf("Kept your existing exclude list (%d entries).", len(priorExclude))
		} else if entry.Tools.HasEnabled {
			_ = writeToolsFilter(name, "include", entry.Tools.DefaultEnabled, false)
			msg = fmt.Sprintf("Applied manifest default (%d tools). %s", len(entry.Tools.DefaultEnabled), refineHint)
		} else {
			_ = writeToolsFilter(name, "include", nil, true)
			msg = fmt.Sprintf("installed with no tool filter (all tools enabled when reachable). Run %s after first connect to prune.", configureHint)
		}
		sep := "."
		if !hasInclude && !hasExclude && !entry.Tools.HasEnabled {
			sep = ";"
		}
		say(fmt.Sprintf("  Couldn't probe server%s %s", sep, msg), "yellow")
		return nil
	}
	if len(probed) == 0 {
		if hasInclude {
			_ = writeToolsFilter(name, "include", priorInclude, false)
		} else {
			_ = writeToolsFilter(name, "include", nil, true)
		}
		say("  Server reported no tools.", "yellow")
		return nil
	}
	if !stdinIsTTY {
		var preferred []string
		if hasInclude {
			preferred = priorInclude
		} else if entry.Tools.HasEnabled {
			preferred = entry.Tools.DefaultEnabled
		}
		if preferred == nil {
			_ = writeToolsFilter(name, "include", nil, true)
		} else {
			set := map[string]bool{}
			for _, n := range probed {
				set[n] = true
			}
			var filtered []string
			for _, n := range preferred {
				if set[n] {
					filtered = append(filtered, n)
				}
			}
			_ = writeToolsFilter(name, "include", filtered, false)
		}
		return nil
	}
	preferred := probed
	if hasInclude {
		preferred = priorInclude
	} else if len(entry.Tools.DefaultEnabled) > 0 {
		preferred = entry.Tools.DefaultEnabled
	}
	preSet := map[string]bool{}
	for _, n := range preferred {
		preSet[n] = true
	}
	checked := make([]bool, len(probed))
	count := 0
	for i, n := range probed {
		checked[i] = preSet[n]
		if checked[i] {
			count++
		}
	}
	say(fmt.Sprintf("  Found %d tool(s). Pre-checked: %d.", len(probed), count), "dim")
	if prompts.Select != nil && !prompts.Select(name, tools, checked) {
		for i := range checked {
			checked[i] = false
		}
	}
	filtered := make([]string, 0, len(probed))
	for i, n := range probed {
		if checked[i] {
			filtered = append(filtered, n)
		}
	}
	if len(filtered) == 0 {
		say(fmt.Sprintf("  No tools selected. Run %s to change.", configureHint), "yellow")
		return writeToolsFilter(name, "include", filtered, false)
	}
	if len(filtered) == len(probed) {
		_ = writeToolsFilter(name, "include", nil, true)
		say(fmt.Sprintf("  ✓ All %d tools enabled (no filter — new tools the server adds later will be auto-enabled).", len(probed)), "green")
		return nil
	}
	_ = writeToolsFilter(name, "include", filtered, false)
	say(fmt.Sprintf("  ✓ %d/%d tools enabled.", len(filtered), len(probed)), "green")
	return nil
}

// UninstallEntry removes config + optional clone dir.
func UninstallEntry(name string, purgeInstallDir bool) (bool, error) {
	removed, err := RemoveMCPServer(name)
	if err != nil {
		return false, err
	}
	if purgeInstallDir {
		clone := filepath.Join(home.Dir(), "mcp-installs", name)
		if _, err := os.Stat(clone); err == nil {
			_ = os.RemoveAll(clone)
			removed = true
		}
	}
	return removed, nil
}
