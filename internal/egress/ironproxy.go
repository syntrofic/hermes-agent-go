// Package egress ports agent/proxy_sources/iron_proxy.py (official v0.23.6): the managed
// iron-proxy daemon, its CA, proxy.yaml, mappings.json, pidfile and management API.
package egress

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	runTimeout          = 30 * time.Second
	startupGrace        = 5 * time.Second
	MgmtAPIKeyEnv       = "HERMES_IRON_PROXY_MGMT_KEY"
	mgmtPortOffset      = 2
	mgmtReloadTimeout   = 15 * time.Second
	DefaultTunnelPort   = 9090
	nonceEnv            = "HERMES_IRON_PROXY_NONCE"
	bitwardenTokenEnvDf = "BWS_ACCESS_TOKEN"
)

// DefaultAllowedHosts is _DEFAULT_ALLOWED_HOSTS.
var DefaultAllowedHosts = []string{
	"openrouter.ai", "*.openrouter.ai", "api.openai.com", "api.anthropic.com", "generativelanguage.googleapis.com",
	"api.x.ai", "api.mistral.ai", "api.groq.com", "api.together.xyz", "api.deepseek.com", "inference.nousresearch.com",
}

type providerSpec struct {
	Name    string
	Hosts   []string
	Headers []string
	Aliases []string
}

// bearerProviders is _BEARER_PROVIDERS in declaration order.
var bearerProviders = []providerSpec{
	{"OPENROUTER_API_KEY", []string{"openrouter.ai", "*.openrouter.ai"}, nil, nil},
	{"OPENAI_API_KEY", []string{"api.openai.com"}, nil, nil},
	{"GROQ_API_KEY", []string{"api.groq.com"}, nil, nil},
	{"TOGETHER_API_KEY", []string{"api.together.xyz"}, nil, nil},
	{"DEEPSEEK_API_KEY", []string{"api.deepseek.com"}, nil, nil},
	{"MISTRAL_API_KEY", []string{"api.mistral.ai"}, nil, nil},
	{"XAI_API_KEY", []string{"api.x.ai"}, nil, nil},
	{"NOUS_API_KEY", []string{"inference.nousresearch.com"}, nil, nil},
}

// headerAuthProviders is _HEADER_AUTH_PROVIDERS in declaration order.
var headerAuthProviders = []providerSpec{
	{"ANTHROPIC_API_KEY", []string{"api.anthropic.com"}, []string{"x-api-key", "Authorization"}, nil},
	{"AZURE_OPENAI_API_KEY", []string{"*.openai.azure.com", "*.cognitiveservices.azure.com", "*.services.ai.azure.com"},
		[]string{"api-key", "Authorization"}, nil},
	{"GEMINI_API_KEY", []string{"generativelanguage.googleapis.com"}, []string{"x-goog-api-key"}, []string{"GOOGLE_API_KEY"}},
}

// NonBearerProviders is _NON_BEARER_PROVIDERS.
var NonBearerProviders = []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "GOOGLE_APPLICATION_CREDENTIALS"}

// DefaultUpstreamDenyCIDRs is _DEFAULT_UPSTREAM_DENY_CIDRS.
var DefaultUpstreamDenyCIDRs = []string{
	"127.0.0.0/8", "::1/128", "169.254.0.0/16", "fe80::/10", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
	"fc00::/7", "::ffff:0:0/96", "100.64.0.0/10", "198.18.0.0/15",
}

var envAllowlist = []string{"PATH", "HOME", "TMPDIR", "TZ", "LANG", "LC_ALL", "LC_CTYPE", "NO_COLOR", "SSL_CERT_DIR",
	"SSL_CERT_FILE", "SYSTEMROOT", "USERPROFILE"}
var envStrip = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"}

// BearerProviderNames is sorted(_BEARER_PROVIDERS).
func BearerProviderNames() []string {
	var out []string
	for _, p := range bearerProviders {
		out = append(out, p.Name)
	}
	sort.Strings(out)
	return out
}

// KnownProviderEnvNames is set(_BEARER_PROVIDERS) | set(_NON_BEARER_PROVIDERS).
func KnownProviderEnvNames() []string {
	out := BearerProviderNames()
	return append(out, NonBearerProviders...)
}

// Env is the process environment the official CLI sees after load_hermes_dotenv: the shell
// environment with ~/.hermes/.env values layered over it.
type Env map[string]string

// ProcessEnv returns os.Environ() overlaid with $HERMES_HOME/.env.
func ProcessEnv() Env {
	e := Env{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			e[k] = v
		}
	}
	for k, v := range dotenv.ParseFile(filepath.Join(home.Dir(), ".env")) {
		e[k] = v
	}
	return e
}

func (e Env) nonEmpty() map[string]bool {
	out := map[string]bool{}
	for k, v := range e {
		if v != "" {
			out[k] = true
		}
	}
	return out
}

// ProxyStatus is iron_proxy.ProxyStatus.
type ProxyStatus struct {
	BinaryPath, BinaryVersion, ConfigPath, CACertPath string
	PID                                               int
	Listening                                         bool
	TunnelPort                                        int
}

// Configured is ProxyStatus.configured.
func (s ProxyStatus) Configured() bool {
	return s.ConfigPath != "" && exists(s.ConfigPath) && s.CACertPath != "" && exists(s.CACertPath)
}

// TokenMapping is iron_proxy.TokenMapping.
type TokenMapping struct {
	ProxyToken   string
	RealEnvName  string
	Hosts        []string
	MatchHeaders []string
	Aliases      []string
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// StateDirRO is _proxy_state_dir_ro.
func StateDirRO() string { return filepath.Join(home.Dir(), "proxy") }

// StateDir is _proxy_state_dir: created, then chmod 0700.
func StateDir() string {
	d := StateDirRO()
	os.MkdirAll(d, 0o777)
	os.Chmod(d, 0o700)
	return d
}

// FindIronProxy is find_iron_proxy(install_if_missing=False): PATH, then the PM store.
func FindIronProxy() string {
	if p, err := exec.LookPath("iron-proxy"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	return pmInstalledBinary()
}

var (
	versionMu    sync.Mutex
	versionCache = map[string]string{}
)

// AllowlistedEnv is allowlisted_env() over env.
func AllowlistedEnv(env Env) []string {
	var out []string
	for _, n := range envAllowlist {
		if v, ok := env[n]; ok {
			out = append(out, n+"="+v)
		}
	}
	return out
}

// Version is iron_proxy_version: `<binary> --version` under the allowlisted env, cached.
func Version(binary string) string {
	versionMu.Lock()
	if v, ok := versionCache[binary]; ok {
		versionMu.Unlock()
		return v
	}
	versionMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--version")
	cmd.Env = AllowlistedEnv(ProcessEnv())
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return ""
		}
	}
	out := so.String()
	if out == "" {
		out = se.String()
	}
	out = strings.TrimSpace(out)
	if out != "" {
		versionMu.Lock()
		versionCache[binary] = out
		versionMu.Unlock()
	}
	return out
}

// writePrivateFile is _write_private_file: 0600 from creation, O_NOFOLLOW, fchmod.
func writePrivateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	f.Chmod(0o600)
	_, err = f.Write(data)
	return err
}

func runQuiet(timeout time.Duration, argv ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Stdin = nil
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("Command '%s' returned non-zero exit status %d.", pyListRepr(argv), ee.ExitCode())
		}
		return err
	}
	return nil
}

func pyListRepr(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = pyval.Repr(a)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// EnsureCACert is ensure_ca_cert: a 10-year CA via the host openssl.
func EnsureCACert() (string, string, error) {
	state := StateDir()
	crt, key := filepath.Join(state, "ca.crt"), filepath.Join(state, "ca.key")
	if exists(crt) && exists(key) {
		return crt, key, nil
	}
	if _, err := exec.LookPath("openssl"); err != nil {
		return "", "", errors.New("openssl not found on PATH. Install OpenSSL (apt: `openssl`, brew: `openssl`) to generate the iron-proxy CA cert.")
	}
	tmp, err := os.MkdirTemp("", "hermes-proxy-ca-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(tmp)
	tk, tc := filepath.Join(tmp, "ca.key"), filepath.Join(tmp, "ca.crt")
	if err := runQuiet(60*time.Second, "openssl", "genrsa", "-out", tk, "4096"); err != nil {
		return "", "", err
	}
	if err := runQuiet(60*time.Second, "openssl", "req", "-x509", "-new", "-nodes", "-key", tk, "-sha256", "-days", "3650",
		"-subj", "/CN=hermes iron-proxy CA", "-addext", "basicConstraints=critical,CA:TRUE",
		"-addext", "keyUsage=critical,keyCertSign", "-out", tc); err != nil {
		return "", "", err
	}
	staged := key + ".staged"
	os.Remove(staged)
	kb, err := os.ReadFile(tk)
	if err != nil {
		return "", "", err
	}
	if err := writePrivateFile(staged, kb); err != nil {
		return "", "", err
	}
	if err := os.Rename(staged, key); err != nil {
		return "", "", err
	}
	cb, err := os.ReadFile(tc)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(crt, cb, 0o644); err != nil {
		return "", "", err
	}
	os.Chmod(crt, 0o644)
	return crt, key, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// MintProxyToken is mint_proxy_token: prefix + 32 hex chars of sha256(urandom(32)).
func MintProxyToken(prefix string) string {
	b := make([]byte, 32)
	rand.Read(b)
	sum := sha256.Sum256(b)
	return prefix + "-" + hex.EncodeToString(sum[:])[:32]
}

func readTextOrEmpty(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
}

func managementTokenPath() string { return filepath.Join(StateDirRO(), "management.token") }

// EnsureManagementToken is ensure_management_token().
func EnsureManagementToken() (string, error) {
	StateDir()
	p := managementTokenPath()
	if t := readTextOrEmpty(p); t != "" {
		return t, nil
	}
	t := MintProxyToken("hermes-mgmt")
	return t, writePrivateFile(p, []byte(t))
}

func parseListen(v any) (string, int, bool) {
	s, ok := v.(string)
	if !ok || !strings.Contains(s, ":") {
		return "", 0, false
	}
	i := strings.LastIndex(s, ":")
	host, ps := s[:i], s[i+1:]
	port, err := strconv.Atoi(strings.TrimSpace(ps))
	if err != nil {
		return "", 0, false
	}
	if host == "" {
		host = "127.0.0.1"
	}
	return host, port, true
}

func configListen(configPath, section string, keys ...string) (string, int, bool) {
	if configPath == "" {
		configPath = filepath.Join(StateDirRO(), "proxy.yaml")
	}
	data := pyval.NewMap()
	if b, err := os.ReadFile(configPath); err == nil {
		if v, err := pyval.FromYAML([]byte(strings.TrimPrefix(string(b), "\ufeff"))); err == nil {
			if m, ok := v.(*pyval.Map); ok {
				data = m
			}
		}
	}
	block, _ := data.Get(section)
	bm, _ := block.(*pyval.Map)
	if bm == nil {
		return parseListen("")
	}
	for _, k := range keys {
		if v, ok := bm.Get(k); ok && truthy(v) {
			return parseListen(v)
		}
	}
	return parseListen("")
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int64:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case *pyval.Map:
		return len(x.Keys) > 0
	}
	return true
}

func probeTarget() (string, int) {
	if h, p, ok := configListen("", "proxy", "tunnel_listen", "http_listen"); ok {
		return h, p
	}
	return "127.0.0.1", DefaultTunnelPort
}

// ReloadProxy is reload_proxy: POST /v1/reload on the management listener.
func ReloadProxy() error {
	pid := readPID()
	if pid == 0 || !pidAlive(pid) {
		return errors.New("iron-proxy is not running — nothing to reload.  Run `hermes egress start`.")
	}
	host, port, ok := configListen("", "management", "listen")
	if !ok {
		return errors.New("The generated proxy.yaml has no management listener (written before reload support).  Re-run `hermes egress setup` and use `hermes egress restart` this one time.")
	}
	token := readTextOrEmpty(managementTokenPath())
	if token == "" {
		return errors.New("management.token is missing — re-run `hermes egress setup`, then `hermes egress restart`.")
	}
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://%s/v1/reload", net.JoinHostPort(host, strconv.Itoa(port))), bytes.NewReader(nil))
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: mgmtReloadTimeout, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach the management API at %s:%d (%s).  If the daemon was started before reload support, run `hermes egress restart` once.", host, port, urlErrorText(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 {
		return nil
	}
	if resp.StatusCode >= 400 {
		buf := make([]byte, 4096)
		n, _ := resp.Body.Read(buf)
		body := []rune(strings.ToValidUTF8(string(buf[:n]), "\ufffd"))
		if len(body) > 500 {
			body = body[:500]
		}
		switch resp.StatusCode {
		case 422:
			return fmt.Errorf("iron-proxy rejected the new config (validation failed; the running ruleset is unchanged): %s", string(body))
		case 401:
			return errors.New("management API rejected our key (401).  The running daemon was started with a different management.token — run `hermes egress restart`.")
		}
		return fmt.Errorf("management reload failed (HTTP %d): %s", resp.StatusCode, string(body))
	}
	return fmt.Errorf("management API returned unexpected status %d", resp.StatusCode)
}

// urlErrorText renders a dial failure like urllib's URLError str(): "<urlopen error [Errno 111] Connection refused>".
func urlErrorText(err error) string {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return "<urlopen error [Errno 111] Connection refused>"
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return "timed out"
	}
	return "<urlopen error " + err.Error() + ">"
}

// pyIsPrivateV4 is ipaddress.IPv4Address.is_private (Python 3.13+ table).
var pyPrivateV4 = []string{"0.0.0.0/8", "10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/29",
	"192.0.0.170/31", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
	"240.0.0.0/4", "255.255.255.255/32"}

func pyIsGlobalV4(a netip.Addr) bool {
	if netip.MustParsePrefix("100.64.0.0/10").Contains(a) {
		return false
	}
	if a == netip.MustParseAddr("192.0.0.9") || a == netip.MustParseAddr("192.0.0.10") {
		return true
	}
	for _, p := range pyPrivateV4 {
		if netip.MustParsePrefix(p).Contains(a) {
			return false
		}
	}
	return true
}

// detectDockerBridgeIP is _detect_docker_bridge_ip.
func detectDockerBridgeIP() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ip", "-4", "-o", "addr", "show", "docker0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	candidate := ""
	for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		parts := strings.Fields(line)
		for i := 0; i < len(parts)-1; i++ {
			if parts[i] == "inet" {
				candidate = strings.SplitN(parts[i+1], "/", 2)[0]
				break
			}
		}
		if candidate != "" {
			break
		}
	}
	a, err := netip.ParseAddr(candidate)
	if err != nil || !a.Is4() || strings.Count(candidate, ".") != 3 {
		return ""
	}
	if a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() || netip.MustParsePrefix("240.0.0.0/4").Contains(a) ||
		a.IsLinkLocalUnicast() || pyIsGlobalV4(a) {
		return ""
	}
	return a.String()
}

func defaultHTTPListen(tunnelPort int) string {
	if runtime.GOOS == "linux" {
		if b := detectDockerBridgeIP(); b != "" && b != "127.0.0.1" {
			return fmt.Sprintf("%s:%d", b, tunnelPort)
		}
	}
	return fmt.Sprintf("127.0.0.1:%d", tunnelPort)
}

// ConfigOptions are build_proxy_config's keyword arguments.
type ConfigOptions struct {
	CACert, CAKey     string
	TunnelPort        int
	AllowedHosts      []string // nil = defaults
	UpstreamDenyCIDRs []string // nil = defaults; empty = opt out
	DenySet           bool
	HTTPListen        []string // nil = detect
}

func strList(xs []string) []any {
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}

func omap(kv ...any) *pyval.Map {
	m := pyval.NewMap()
	for i := 0; i < len(kv); i += 2 {
		m.Set(kv[i].(string), kv[i+1])
	}
	return m
}

// BuildProxyConfig is build_proxy_config (iron-proxy v0.39.0 schema).
func BuildProxyConfig(mappings []TokenMapping, o ConfigOptions) *pyval.Map {
	hosts := append([]string{}, o.AllowedHosts...)
	if len(o.AllowedHosts) == 0 {
		hosts = append([]string{}, DefaultAllowedHosts...)
	}
	for _, m := range mappings {
		for _, h := range m.Hosts {
			if !contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
	}
	deny := DefaultUpstreamDenyCIDRs
	if o.DenySet {
		deny = o.UpstreamDenyCIDRs
	}
	var rules []any
	for _, m := range mappings {
		hdrs := m.MatchHeaders
		if len(hdrs) == 0 {
			hdrs = []string{"Authorization"}
		}
		var hr []any
		for _, h := range m.Hosts {
			hr = append(hr, omap("host", h))
		}
		if hr == nil {
			hr = []any{}
		}
		rules = append(rules, omap(
			"source", omap("type", "env", "var", m.RealEnvName),
			"replace", omap("proxy_value", m.ProxyToken, "match_headers", strList(hdrs), "match_query", true,
				"match_body", false, "require", true),
			"rules", hr))
	}
	if rules == nil {
		rules = []any{}
	}
	primary := ""
	if len(o.HTTPListen) > 0 {
		primary = o.HTTPListen[0]
	} else {
		primary = defaultHTTPListen(o.TunnelPort)
	}
	bind := primary
	if i := strings.LastIndex(primary, ":"); i >= 0 {
		bind = primary[:i]
	}
	if bind == "" {
		bind = "127.0.0.1"
	}
	return omap(
		"dns", omap("listen", "127.0.0.1:0", "proxy_ip", "127.0.0.1"),
		"proxy", omap("tunnel_listen", primary, "http_listen", fmt.Sprintf("%s:%d", bind, o.TunnelPort+1),
			"https_listen", "127.0.0.1:0", "max_request_body_bytes", int64(16*1024*1024), "max_response_body_bytes", int64(0),
			"upstream_response_header_timeout", "120s", "upstream_deny_cidrs", strList(deny)),
		"metrics", omap("listen", "127.0.0.1:0"),
		"management", omap("listen", fmt.Sprintf("127.0.0.1:%d", o.TunnelPort+mgmtPortOffset), "api_key_env", MgmtAPIKeyEnv),
		"tls", omap("ca_cert", o.CACert, "ca_key", o.CAKey, "cert_cache_size", int64(1000), "leaf_cert_expiry_hours", int64(168)),
		"transforms", []any{
			omap("name", "allowlist", "config", omap("domains", strList(hosts))),
			omap("name", "secrets", "config", omap("secrets", rules)),
		},
		"log", omap("level", "info"),
	)
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func openPrivateAppend(path string, strictChmod bool) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil && strictChmod {
		f.Close()
		return nil, err
	}
	return f, nil
}

// EnsureAuditLog is ensure_audit_log.
func EnsureAuditLog(path string) error {
	f, err := openPrivateAppend(path, true)
	if err != nil {
		return fmt.Errorf("Refusing to start: could not pre-create audit log %s with restrictive permissions (%s).  Move or chmod any existing file at that path and retry.", path, pyOSError(err))
	}
	return f.Close()
}

// pyOSError renders an *os.PathError like Python's OSError str().
func pyOSError(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		var no syscall.Errno
		if errors.As(pe.Err, &no) {
			return fmt.Sprintf("[Errno %d] %s: %s", int(no), pyStrerror(no), pyval.Repr(pe.Path))
		}
	}
	return err.Error()
}

func pyStrerror(no syscall.Errno) string {
	s := no.Error()
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	f, err := os.CreateTemp(dir, "."+stem+"_*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	f.Chmod(mode)
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	f.Sync()
	f.Close()
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// WriteProxyConfig is write_proxy_config: hermes_yaml.safe_dump(sort_keys=False), 0600.
func WriteProxyConfig(cfg *pyval.Map) (string, error) {
	p := filepath.Join(StateDir(), "proxy.yaml")
	return p, atomicWrite(p, []byte(pyval.YAMLDump(cfg)+"\n"), 0o600)
}

type mappingJSON struct {
	ProxyToken    string   `json:"proxy_token"`
	EnvName       string   `json:"env_name"`
	UpstreamHosts []string `json:"upstream_hosts"`
	MatchHeaders  []string `json:"match_headers"`
	AliasEnvNames []string `json:"alias_env_names"`
}

func nz(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

// WriteMappings is write_mappings: atomic_json_write(indent=2, ensure_ascii=False), 0600.
func WriteMappings(ms []TokenMapping) (string, error) {
	payload := struct {
		Version int           `json:"version"`
		Tokens  []mappingJSON `json:"tokens"`
	}{Version: 1, Tokens: []mappingJSON{}}
	for _, m := range ms {
		payload.Tokens = append(payload.Tokens, mappingJSON{m.ProxyToken, m.RealEnvName, nz(m.Hosts), nz(m.MatchHeaders), nz(m.Aliases)})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(payload); err != nil {
		return "", err
	}
	p := filepath.Join(StateDir(), "mappings.json")
	return p, atomicWrite(p, bytes.TrimRight(buf.Bytes(), "\n"), 0o600)
}

// LoadMappings is load_mappings (empty on any error).
func LoadMappings() []TokenMapping {
	return LoadMappingsAt(StateDir())
}

// LoadMappingsAt reads an explicit proxy directory without creating it.
func LoadMappingsAt(dir string) []TokenMapping {
	f := filepath.Join(dir, "mappings.json")
	b, err := os.ReadFile(f)
	if err != nil {
		return nil
	}
	v, err := pyval.FromJSON([]byte(strings.TrimPrefix(string(b), "\ufeff")))
	if err != nil {
		return nil
	}
	payload, ok := v.(*pyval.Map)
	if !ok {
		return nil
	}
	toks, _ := payload.Get("tokens")
	items, _ := toks.([]any)
	var out []TokenMapping
	for _, it := range items {
		m, ok := it.(*pyval.Map)
		if !ok {
			continue
		}
		pt, ok1 := m.Get("proxy_token")
		en, ok2 := m.Get("env_name")
		if !ok1 || !ok2 {
			continue
		}
		pts, ok1 := pt.(string)
		ens, ok2 := en.(string)
		if !ok1 || !ok2 {
			continue
		}
		hosts := anyStrings(m, "upstream_hosts", nil)
		hdrs := anyStrings(m, "match_headers", []string{"Authorization"})
		al := anyStrings(m, "alias_env_names", nil)
		out = append(out, TokenMapping{pts, ens, hosts, hdrs, al})
	}
	return out
}

func anyStrings(m *pyval.Map, key string, dflt []string) []string {
	v, _ := m.Get(key)
	xs, _ := v.([]any)
	if len(xs) == 0 {
		return dflt
	}
	var out []string
	for _, x := range xs {
		out = append(out, pyval.Str(x))
	}
	return out
}

// DiscoverProviderMappings is discover_provider_mappings.
func DiscoverProviderMappings(available []string, env Env) []TokenMapping {
	names := map[string]bool{}
	if available != nil {
		for _, n := range available {
			names[n] = true
		}
	} else {
		names = env.nonEmpty()
	}
	specs := []providerSpec{}
	for _, p := range bearerProviders {
		specs = append(specs, providerSpec{p.Name, p.Hosts, []string{"Authorization"}, nil})
	}
	specs = append(specs, headerAuthProviders...)
	var out []TokenMapping
	for _, s := range specs {
		hit := names[s.Name]
		for _, a := range s.Aliases {
			hit = hit || names[a]
		}
		if hit {
			prefix := strings.ReplaceAll(strings.ToLower(s.Name), "_api_key", "")
			out = append(out, TokenMapping{MintProxyToken(prefix), s.Name, s.Hosts, s.Headers, s.Aliases})
		}
	}
	return out
}

// DiscoverUncoveredProviders is discover_uncovered_providers.
func DiscoverUncoveredProviders(available []string, env Env) []string {
	names := map[string]bool{}
	if available != nil {
		for _, n := range available {
			names[n] = true
		}
	} else {
		names = env.nonEmpty()
	}
	var out []string
	for _, n := range NonBearerProviders {
		if names[n] {
			out = append(out, n)
		}
	}
	return out
}

// MergeMappings is merge_mappings.
func MergeMappings(existing, discovered []TokenMapping, rotate bool) []TokenMapping {
	by := map[string]TokenMapping{}
	if !rotate {
		for _, m := range existing {
			by[m.RealEnvName] = m
		}
	}
	var out []TokenMapping
	for _, d := range discovered {
		if e, ok := by[d.RealEnvName]; ok {
			d.ProxyToken = e.ProxyToken
		}
		out = append(out, d)
	}
	return out
}

func pidfile() string { return filepath.Join(StateDir(), "iron-proxy.pid") }

func readPID() int {
	return readPIDAt(StateDirRO())
}

func readPIDAt(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, "iron-proxy.pid"))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff")))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func procStarttime(pid int) string {
	start, err := proc.ProcessStartTime(pid)
	if err != nil {
		return ""
	}
	return strconv.FormatUint(start, 10)
}

func noncePath() string { return filepath.Join(StateDirRO(), "iron-proxy.nonce") }

var processNonce string

func readPersistedNonce() string {
	f, err := os.OpenFile(noncePath(), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		if s, ok := st.Sys().(*syscall.Stat_t); ok && int(s.Uid) != os.Getuid() {
			return ""
		}
	}
	buf := make([]byte, 256)
	n, _ := f.Read(buf)
	return strings.TrimSpace(strings.ToValidUTF8(string(buf[:n]), ""))
}

// pidAlive is _pid_alive: alive AND an iron-proxy process (nonce, then argv0, then ps).
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	var cands []string
	for _, n := range []string{processNonce, readPersistedNonce()} {
		if n != "" && !contains(cands, n) {
			cands = append(cands, n)
		}
	}
	if len(cands) > 0 && contains(cands, proc.ProcessEnv(pid, nonceEnv)) {
		return true
	}
	if args := proc.ProcessArgv(pid); len(args) > 0 {
		return strings.HasPrefix(filepath.Base(args[0]), "iron-proxy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output(); err == nil {
		return strings.HasPrefix(filepath.Base(strings.TrimSpace(string(out))), "iron-proxy")
	}
	return false
}

// StartOptions are start_proxy's keyword arguments.
type StartOptions struct {
	InstallIfMissing bool
	RefreshBitwarden bool
	Bitwarden        *pyval.Map
	Env              Env
}

// StartProxy is start_proxy: spawn the daemon detached and wait for its tunnel listener.
func StartProxy(o StartOptions) (ProxyStatus, error) {
	if p := readPID(); p != 0 && pidAlive(p) {
		return GetStatus(), nil
	}
	bin := FindIronProxy()
	if bin == "" && o.InstallIfMissing {
		bin = pmEnsureQuiet()
	}
	if bin == "" {
		return ProxyStatus{}, errors.New("iron-proxy binary not available — run `hermes egress install`.")
	}
	cfg := filepath.Join(StateDir(), "proxy.yaml")
	if !exists(cfg) {
		return ProxyStatus{}, fmt.Errorf("iron-proxy config not found at %s. Run `hermes egress setup` first.", cfg)
	}
	env, err := buildSubprocessEnv(o)
	if err != nil {
		return ProxyStatus{}, err
	}
	if _, _, ok := configListen(cfg, "management", "listen"); ok {
		t, err := EnsureManagementToken()
		if err != nil {
			return ProxyStatus{}, err
		}
		env[MgmtAPIKeyEnv] = t
	}
	processNonce = randomHex(32)
	env[nonceEnv] = processNonce
	logPath := filepath.Join(StateDir(), "iron-proxy.log")
	cmd, exited, err := spawnDaemon(bin, cfg, env, logPath)
	if err != nil {
		return ProxyStatus{}, err
	}
	pf := pidfile()
	if err := writePidfileSafely(pf, cmd.Process.Pid); err != nil {
		killAndWait(cmd, exited)
		return ProxyStatus{}, err
	}
	abort := func(msg string, kill bool) error {
		tail := tailLog(logPath, 20)
		if kill {
			killAndWait(cmd, exited)
		}
		os.Remove(pf)
		return fmt.Errorf("%sLast log lines:\n%s", msg, tail)
	}
	exitedErr := func() error {
		return abort(fmt.Sprintf("iron-proxy exited immediately (code %d). ", cmd.ProcessState.ExitCode()), false)
	}
	host, port := probeTarget()
	deadline := time.Now().Add(startupGrace)
	listening := false
	for {
		select {
		case <-exited:
			return ProxyStatus{}, exitedErr()
		default:
		}
		if portListening(host, port) {
			listening = true
			break
		}
		if !time.Now().Before(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	select {
	case <-exited:
		return ProxyStatus{}, exitedErr()
	default:
	}
	if !listening {
		return ProxyStatus{}, abort(fmt.Sprintf("iron-proxy did not bind %s:%d within %ds.  Process was killed.  ", host, port, int(startupGrace/time.Second)), true)
	}
	return GetStatus(), nil
}

func spawnDaemon(bin, cfg string, env Env, logPath string) (*exec.Cmd, chan struct{}, error) {
	lf, err := openPrivateAppend(logPath, false)
	if err != nil {
		return nil, nil, fmt.Errorf("Refusing to write iron-proxy log %s: %s.  Remove that path manually and retry.", logPath, pyOSError(err))
	}
	defer lf.Close()
	if st, err := lf.Stat(); err == nil {
		if s, ok := st.Sys().(*syscall.Stat_t); ok && int(s.Uid) != os.Getuid() {
			return nil, nil, fmt.Errorf("iron-proxy log %s has unexpected owner uid=%d; refusing to write.", logPath, s.Uid)
		}
	}
	cmd := exec.Command(bin, "-config", cfg)
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		cmd.Env = append(cmd.Env, k+"="+env[k])
	}
	cmd.Stdout, cmd.Stderr = lf, lf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("failed to spawn iron-proxy: %s", err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	return cmd, exited, nil
}

func writePidfileSafely(pf string, pid int) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL | syscall.O_NOFOLLOW
	f, err := os.OpenFile(pf, flags, 0o600)
	if err != nil && os.IsExist(err) {
		if p := readPID(); p != 0 && pidAlive(p) {
			return fmt.Errorf("Another iron-proxy start appears to be in progress (pidfile %s -> pid %d).  Run `hermes egress stop` if that proxy is stuck.", pf, p)
		}
		os.Remove(pf)
		f, err = os.OpenFile(pf, flags, 0o600)
	}
	if err != nil {
		return fmt.Errorf("Refusing to write pidfile %s: %s.  Remove that path manually and retry.", pf, pyOSError(err))
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		if s, ok := st.Sys().(*syscall.Stat_t); ok && int(s.Uid) != os.Getuid() {
			return fmt.Errorf("pidfile %s has unexpected owner uid=%d", pf, s.Uid)
		}
	}
	if _, err := f.WriteString(strconv.Itoa(pid)); err != nil {
		return err
	}
	if processNonce != "" {
		writePrivateFile(strings.TrimSuffix(pf, ".pid")+".nonce", []byte(processNonce))
	}
	return nil
}

func killAndWait(cmd *exec.Cmd, exited chan struct{}) {
	if cmd.Process.Signal(syscall.SIGTERM) != nil {
		return
	}
	select {
	case <-exited:
		return
	case <-time.After(2 * time.Second):
	}
	cmd.Process.Kill()
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
	}
}

func buildSubprocessEnv(o StartOptions) (Env, error) {
	parent := o.Env
	if parent == nil {
		parent = ProcessEnv()
	}
	env := Env{}
	for _, n := range envAllowlist {
		if v, ok := parent[n]; ok {
			env[n] = v
		}
	}
	ms := LoadMappings()
	needed := map[string]bool{}
	aliases := map[string][]string{}
	for _, m := range ms {
		needed[m.RealEnvName] = true
		if len(m.Aliases) > 0 {
			aliases[m.RealEnvName] = m.Aliases
		}
	}
	for name := range needed {
		if v, ok := parent[name]; ok {
			env[name] = v
			continue
		}
		for _, a := range aliases[name] {
			if parent[a] != "" {
				env[name] = parent[a]
				break
			}
		}
	}
	if o.RefreshBitwarden && o.Bitwarden != nil {
		if err := refreshFromBitwarden(env, needed, o.Bitwarden, parent); err != nil {
			return nil, err
		}
	}
	for _, n := range envStrip {
		delete(env, n)
	}
	if _, ok := env["NO_COLOR"]; !ok {
		env["NO_COLOR"] = "1"
	}
	return env, nil
}

// StopProxy is stop_proxy: SIGTERM, up to 5s, then SIGKILL unless the pid was recycled.
func StopProxy() bool {
	pid := readPID()
	if pid == 0 || !pidAlive(pid) {
		forgetDaemon()
		return false
	}
	before := procStarttime(pid)
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		forgetDaemon()
		return false
	}
	deadline := time.Now().Add(5 * time.Second)
	stopped := false
	for time.Now().Before(deadline) {
		if !pidAlive(pid) {
			stopped = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !stopped {
		after := procStarttime(pid)
		if !((before != "" && after != "" && before != after) || !pidAlive(pid)) {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	forgetDaemon()
	return true
}

func forgetDaemon() {
	os.Remove(pidfile())
	os.Remove(noncePath())
	processNonce = ""
}

// GetStatus is get_status.
func GetStatus() ProxyStatus {
	return getStatusAt(StateDirRO(), false)
}

// DashboardStatus only probes a loopback listener. An edited proxy.yaml
// must not turn the dashboard status page into a remote TCP probe.
func DashboardStatus(dir string) ProxyStatus {
	return getStatusAt(dir, true)
}

func getStatusAt(st string, localOnly bool) ProxyStatus {
	var s ProxyStatus
	host, port, ok := configListen(filepath.Join(st, "proxy.yaml"), "proxy", "tunnel_listen", "http_listen")
	if !ok {
		host, port = "127.0.0.1", DefaultTunnelPort
	}
	s.TunnelPort = port
	if b := FindIronProxy(); b != "" {
		s.BinaryPath, s.BinaryVersion = b, Version(b)
	}
	if c := filepath.Join(st, "proxy.yaml"); exists(c) {
		s.ConfigPath = c
	}
	if c := filepath.Join(st, "ca.crt"); exists(c) {
		s.CACertPath = c
	}
	if p := readPIDAt(st); p != 0 && pidAlive(p) {
		s.PID = p
		if localOnly && host == "localhost" {
			host = "127.0.0.1"
		}
		if !localOnly || net.ParseIP(host).IsLoopback() {
			s.Listening = portListening(host, port)
		}
	}
	return s
}

func portListening(host string, port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 500*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func tailLog(path string, lines int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "(no log file)"
		}
		return fmt.Sprintf("(could not read log: %s)", pyOSError(err))
	}
	if len(b) > 8192 {
		b = b[len(b)-8192:]
	}
	ls := splitLines(strings.ToValidUTF8(string(b), "\ufffd"))
	if len(ls) > lines {
		ls = ls[len(ls)-lines:]
	}
	return strings.Join(ls, "\n")
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func trimSpace(s string) string { return strings.TrimSpace(s) }
func sortStrings(xs []string)   { sort.Strings(xs) }
func toAny(xs []string) []any   { return strList(xs) }
