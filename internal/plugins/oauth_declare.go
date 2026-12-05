package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// OAuth declaration parse / notice / surface (plugin_oauth.py). Deep admission
// (IdP allowlists, live PKCE, grants) stays leftover — D203/validate fail-closed.

var (
	oauthIDRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	oauthEnvRe  = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	oauthHostRe = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z](?:[a-z0-9-]*[a-z0-9])?$`)
	oauthPathRe = regexp.MustCompile(`^/(?:[A-Za-z0-9._~-]+/)*[A-Za-z0-9._~-]*$`)
)

// OAuthClient is official plugin_oauth.OAuthClient (env names only — never values).
type OAuthClient struct {
	ID               string
	AuthorizeURL     string
	TokenURL         string
	Scopes           []string
	ClientIDEnv      string
	Hosts            []string
	ClientSecretEnv  string
	AuthorizeParams  [][2]string
	ScopeSeparator   string
	RedirectPort     int
	RedirectPath     string
	RedirectHost     string
}

// Fingerprint is official OAuthClient.fingerprint (defaults omitted).
func (c OAuthClient) Fingerprint() string {
	type fp struct {
		ID              string              `json:"id"`
		AuthorizeURL    string              `json:"authorize_url"`
		TokenURL        string              `json:"token_url"`
		Scopes          []string            `json:"scopes"`
		ClientIDEnv     string              `json:"client_id_env"`
		Hosts           []string            `json:"hosts"`
		ClientSecretEnv string              `json:"client_secret_env"`
		AuthorizeParams map[string]string   `json:"authorize_params,omitempty"`
		ScopeSeparator  string              `json:"scope_separator,omitempty"`
		RedirectPort    int                 `json:"redirect_port,omitempty"`
		RedirectPath    string              `json:"redirect_path,omitempty"`
		RedirectHost    string              `json:"redirect_host,omitempty"`
	}
	row := fp{
		ID: c.ID, AuthorizeURL: c.AuthorizeURL, TokenURL: c.TokenURL,
		Scopes: c.Scopes, ClientIDEnv: c.ClientIDEnv, Hosts: c.Hosts,
		ClientSecretEnv: c.ClientSecretEnv,
	}
	if len(c.AuthorizeParams) > 0 {
		row.AuthorizeParams = map[string]string{}
		for _, p := range c.AuthorizeParams {
			row.AuthorizeParams[p[0]] = p[1]
		}
	}
	if c.ScopeSeparator != "" && c.ScopeSeparator != " " {
		row.ScopeSeparator = c.ScopeSeparator
	}
	if c.RedirectPort != 0 {
		row.RedirectPort = c.RedirectPort
	}
	if c.RedirectPath != "" && c.RedirectPath != "/callback" {
		row.RedirectPath = c.RedirectPath
	}
	if c.RedirectHost != "" && c.RedirectHost != "127.0.0.1" {
		row.RedirectHost = c.RedirectHost
	}
	b, _ := json.Marshal(row)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ParseOAuthClients is official parse_oauth_clients. hermesOwnedEnv names are
// refused as client_id_env/client_secret_env (inject fixture set; full registry
// probe stays leftover with deep admission).
func ParseOAuthClients(manifest map[string]any, hermesOwnedEnv map[string]bool) (clients []OAuthClient, problems []string) {
	if manifest == nil {
		return nil, nil
	}
	raw := manifest["oauth"]
	if raw == nil {
		return nil, nil
	}
	if list, ok := raw.([]any); ok && len(list) == 0 {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, []string{"oauth: must be a list of client entries"}
	}
	seen := map[string]bool{}
	for index, entry := range list {
		where := fmt.Sprintf("oauth[%d]", index)
		m, isMap := entry.(map[string]any)
		var entryProblems []string
		if !isMap {
			entryProblems = []string{where + ": must be a mapping"}
		} else {
			entryProblems = oauthEntryProblems(m, where, hermesOwnedEnv)
			if len(entryProblems) == 0 {
				id, _ := m["id"].(string)
				if seen[id] {
					entryProblems = []string{fmt.Sprintf("%s.id: %q is declared twice", where, id)}
				} else {
					seen[id] = true
				}
			}
		}
		problems = append(problems, entryProblems...)
		if len(entryProblems) == 0 {
			clients = append(clients, oauthClientFromEntry(m))
		}
	}
	return clients, problems
}

func oauthURLProblems(where string, raw any) []string {
	s, ok := raw.(string)
	if !ok {
		return []string{where + ": must be an absolute URL without user info or fragment"}
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return []string{where + ": must be an absolute URL without user info or fragment"}
	}
	if u.Scheme != "https" {
		return []string{where + ": must use https"}
	}
	return nil
}

func oauthEntryProblems(entry map[string]any, where string, hermesOwnedEnv map[string]bool) []string {
	var problems []string
	oauthID, _ := entry["id"].(string)
	if !oauthIDRe.MatchString(oauthID) {
		problems = append(problems, fmt.Sprintf("%s.id: %q must be lowercase letters, digits and dashes", where, entry["id"]))
	}
	for _, field := range []string{"authorize_url", "token_url"} {
		problems = append(problems, oauthURLProblems(where+"."+field, entry[field])...)
	}
	scopes, ok := entry["scopes"].([]any)
	if !ok || len(scopes) == 0 {
		problems = append(problems, where+".scopes: must be a non-empty list of scope strings")
	} else {
		for _, s := range scopes {
			ss, ok := s.(string)
			if !ok || strings.TrimSpace(ss) == "" {
				problems = append(problems, where+".scopes: must be a non-empty list of scope strings")
				break
			}
		}
	}
	for _, field := range []struct {
		name     string
		required bool
	}{{"client_id_env", true}, {"client_secret_env", false}} {
		name, _ := entry[field.name].(string)
		if field.required || name != "" {
			if !oauthEnvRe.MatchString(name) {
				problems = append(problems, fmt.Sprintf("%s.%s: %q must be an UPPER_SNAKE environment variable name", where, field.name, entry[field.name]))
			} else if hermesOwnedEnv[name] {
				problems = append(problems, fmt.Sprintf("%s.%s: %s is a variable Hermes uses itself; declare the plugin's own", where, field.name, name))
			}
		}
	}
	hosts, ok := entry["hosts"].([]any)
	if !ok || len(hosts) == 0 {
		problems = append(problems, where+".hosts: must list lowercase DNS host names (no scheme, port, path or IP address)")
	} else {
		for _, h := range hosts {
			hs, ok := h.(string)
			if !ok || !oauthHostRe.MatchString(hs) {
				problems = append(problems, where+".hosts: must list lowercase DNS host names (no scheme, port, path or IP address)")
				break
			}
		}
	}
	params := entry["authorize_params"]
	if params == nil {
		params = map[string]any{}
	}
	if pm, ok := params.(map[string]any); ok {
		for k, v := range pm {
			if _, ok := v.(string); !ok {
				problems = append(problems, where+".authorize_params: must map strings to strings")
				break
			}
			_ = k
		}
	} else {
		problems = append(problems, where+".authorize_params: must map strings to strings")
	}
	sep, _ := entry["scope_separator"].(string)
	if entry["scope_separator"] != nil && sep != " " && sep != "," {
		problems = append(problems, where+".scope_separator: must be a space or a comma")
	}
	if entry["scope_separator"] == nil {
		sep = " "
	}
	port := 0
	switch p := entry["redirect_port"].(type) {
	case nil:
		port = 0
	case int:
		port = p
	case int64:
		port = int(p)
	case float64:
		port = int(p)
	case bool:
		problems = append(problems, where+".redirect_port: must be a port number from 1024 to 65535")
		port = -1
	default:
		problems = append(problems, where+".redirect_port: must be a port number from 1024 to 65535")
		port = -1
	}
	if port != -1 && !(port == 0 || (port >= 1024 && port <= 65535)) {
		problems = append(problems, where+".redirect_port: must be a port number from 1024 to 65535")
	}
	path, _ := entry["redirect_path"].(string)
	if entry["redirect_path"] == nil {
		path = "/callback"
	}
	if strings.Contains(path, "//") || !oauthPathRe.MatchString(path) || pathHasDotSegment(path) {
		problems = append(problems, where+".redirect_path: must be a URL path starting with / (letters, digits, ._~-/; no // or . / .. segments)")
	}
	host, _ := entry["redirect_host"].(string)
	if entry["redirect_host"] == nil {
		host = "127.0.0.1"
	}
	if host != "127.0.0.1" && host != "localhost" {
		problems = append(problems, where+".redirect_host: must be 127.0.0.1 or localhost")
	}
	return problems
}

func pathHasDotSegment(path string) bool {
	for _, p := range strings.Split(path, "/") {
		if p == "." || p == ".." {
			return true
		}
	}
	return false
}

func oauthClientFromEntry(entry map[string]any) OAuthClient {
	scopes := []string{}
	for _, s := range entry["scopes"].([]any) {
		scopes = append(scopes, s.(string))
	}
	hosts := []string{}
	for _, h := range entry["hosts"].([]any) {
		hosts = append(hosts, h.(string))
	}
	var params [][2]string
	if pm, ok := entry["authorize_params"].(map[string]any); ok {
		keys := make([]string, 0, len(pm))
		for k := range pm {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			params = append(params, [2]string{k, pm[k].(string)})
		}
	}
	sep, _ := entry["scope_separator"].(string)
	if sep == "" {
		sep = " "
	}
	port := 0
	switch p := entry["redirect_port"].(type) {
	case int:
		port = p
	case int64:
		port = int(p)
	case float64:
		port = int(p)
	}
	path, _ := entry["redirect_path"].(string)
	if path == "" {
		path = "/callback"
	}
	rhost, _ := entry["redirect_host"].(string)
	if rhost == "" {
		rhost = "127.0.0.1"
	}
	secret, _ := entry["client_secret_env"].(string)
	return OAuthClient{
		ID: entry["id"].(string), AuthorizeURL: entry["authorize_url"].(string),
		TokenURL: entry["token_url"].(string), Scopes: scopes, ClientIDEnv: entry["client_id_env"].(string),
		Hosts: hosts, ClientSecretEnv: secret, AuthorizeParams: params, ScopeSeparator: sep,
		RedirectPort: port, RedirectPath: path, RedirectHost: rhost,
	}
}

func oauthIDPHosts(c OAuthClient) string {
	seen := map[string]bool{}
	var hosts []string
	for _, raw := range []string{c.AuthorizeURL, c.TokenURL} {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || seen[u.Hostname()] {
			continue
		}
		seen[u.Hostname()] = true
		hosts = append(hosts, u.Hostname())
	}
	return strings.Join(hosts, ", ")
}

// OAuthNotice is official oauth_notice (install/show typography). Empty when none.
func OAuthNotice(manifest map[string]any) string {
	clients, _ := ParseOAuthClients(manifest, nil)
	if len(clients) == 0 {
		return ""
	}
	name := "<plugin>"
	if n, _ := manifest["name"].(string); strings.TrimSpace(n) != "" {
		name = strings.TrimSpace(n)
	}
	var parts []string
	for _, c := range clients {
		parts = append(parts, fmt.Sprintf(
			"Signs in to %s at %s for %s with `hermes auth add %s:%s` (Hermes stores and refreshes the token; the plugin never receives it)",
			c.ID, oauthIDPHosts(c), strings.Join(c.Hosts, ", "), name, c.ID))
	}
	return strings.Join(parts, "; ")
}

// OAuthSurface is official oauth_surface lines for re-pin consent delta.
func OAuthSurface(manifest map[string]any) []string {
	clients, _ := ParseOAuthClients(manifest, nil)
	seen := map[string]bool{}
	var out []string
	for _, c := range clients {
		line := fmt.Sprintf("%s (%s -> %s; %s)", c.ID, oauthIDPHosts(c), strings.Join(c.Hosts, ", "), strings.Join(c.Scopes, " "))
		if !seen[line] {
			seen[line] = true
			out = append(out, line)
		}
	}
	sort.Strings(out)
	return out
}
