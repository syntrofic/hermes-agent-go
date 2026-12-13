package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

var (
	ErrUnlockRequired = errors.New("password manager is locked")
	ErrNotFound       = errors.New("vault item was not found")
)

var ansiSequence = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)

// LoginBackend is the common 1Password/Bitwarden login-source contract.
// Values are resolved only for a fill, after the page origin has been checked.
type LoginBackend struct {
	Profile     string
	Name        string
	DisplayName string
	Prefix      string
	needsUnlock bool
	itemVaults  map[string]string
}

func NewLoginBackend(profile, name string) *LoginBackend {
	backend := &LoginBackend{Profile: profile, Name: name, itemVaults: map[string]string{}, needsUnlock: true}
	switch name {
	case "onepassword":
		backend.DisplayName, backend.Prefix = "1Password", "op:"
	case "bitwarden":
		backend.DisplayName, backend.Prefix = "Bitwarden", "bw:"
	}
	return backend
}

func EnabledLoginBackends(profile string) []*LoginBackend {
	out := []*LoginBackend{}
	for _, name := range []string{"onepassword", "bitwarden"} {
		if IsProfileEnabled(profile, name) {
			out = append(out, NewLoginBackend(profile, name))
		}
	}
	return out
}

func BackendForHandle(profile, handle string) *LoginBackend {
	for _, backend := range EnabledLoginBackends(profile) {
		if backend.Owns(handle) {
			return backend
		}
	}
	return nil
}

// NameValue returns the manager class name without colliding with the
// vaultBackend transport interface's Name method.
func (b *LoginBackend) NameValue() string {
	if b == nil {
		return ""
	}
	return b.Name
}

func (b *LoginBackend) Owns(handle string) bool {
	return b != nil && b.Prefix != "" && strings.HasPrefix(handle, b.Prefix)
}

func (b *LoginBackend) IsUnlocked() bool {
	if b == nil || b.Name == "" || b.Prefix == "" {
		return false
	}
	if !b.needsUnlock {
		return true
	}
	if b.Name == "onepassword" && ProfileSecret(b.Profile, b.serviceTokenEnv()) != "" {
		return true
	}
	return IsProfileUnlocked(b.Profile, b.Name)
}

func (b *LoginBackend) serviceTokenEnv() string {
	if value := managerString(b.Profile, b.Name, "service_account_token_env"); value != "" {
		return value
	}
	return "OP_SERVICE_ACCOUNT_TOKEN"
}

func (b *LoginBackend) binary() (string, error) {
	if b == nil {
		return "", errors.New("unknown vault backend")
	}
	path := managerBinary(b.Profile, b.Name)
	if path == "" {
		return "", fmt.Errorf("%s CLI not found — install it or set vault.%s.binary_path", b.Name, b.Name)
	}
	return path, nil
}

func sortedEnv(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, key+"="+env[key])
	}
	return out
}

func copyAllowedEnv(allow []string) map[string]string {
	out := map[string]string{}
	for _, key := range allow {
		if value, ok := os.LookupEnv(key); ok {
			out[key] = value
		}
	}
	out["NO_COLOR"] = "1"
	return out
}

var opEnvAllow = []string{
	"PATH", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "SystemRoot",
	"TMPDIR", "TMP", "TEMP", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "OP_CONFIG_DIR",
	"OP_ACCOUNT", "OP_LOAD_DESKTOP_APP_SETTINGS",
}

var bwEnvAllow = []string{
	"PATH", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "SystemRoot",
	"TMPDIR", "TMP", "TEMP", "XDG_CONFIG_HOME", "BITWARDENCLI_APPDATA_DIR",
}

func (b *LoginBackend) childEnv(token string) map[string]string {
	if b.Name == "bitwarden" {
		env := copyAllowedEnv(bwEnvAllow)
		if token != "" {
			env["BW_SESSION"] = token
		}
		return env
	}
	env := copyAllowedEnv(opEnvAllow)
	for _, key := range []string{"OP_CONNECT_HOST", "OP_CONNECT_TOKEN"} {
		if value := ProfileSecret(b.Profile, key); value != "" {
			env[key] = value
		}
	}
	if account := managerString(b.Profile, b.Name, "account"); account != "" {
		env["OP_ACCOUNT"] = account
	}
	if serviceToken := ProfileSecret(b.Profile, b.serviceTokenEnv()); serviceToken != "" {
		env["OP_SERVICE_ACCOUNT_TOKEN"] = serviceToken
	} else if token != "" {
		if account := managerString(b.Profile, b.Name, "account"); account != "" {
			env["OP_SESSION_"+account] = token
		} else {
			env["OP_SESSION"] = token
		}
	}
	return env
}

func runManager(ctx context.Context, binary string, args []string, env map[string]string, stdin []byte) (stdout, stderr []byte, exitCode int, err error) {
	result := proc.Run(ctx, proc.Cmd{Argv: append([]string{binary}, args...), Env: sortedEnv(env), Stdin: stdin, Timeout: 30 * time.Second, MaxOutput: 8 << 20})
	if result.Err != nil {
		return nil, nil, result.ExitCode, fmt.Errorf("failed to invoke manager CLI: %w", result.Err)
	}
	if result.TimedOut {
		return nil, nil, result.ExitCode, errors.New("password manager command timed out")
	}
	return result.Stdout, result.Stderr, result.ExitCode, nil
}

func cleanManagerError(stderr []byte, secrets ...string) string {
	message := strings.TrimSpace(ansiSequence.ReplaceAllString(string(stderr), ""))
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[REDACTED]")
		}
	}
	if len(message) > 300 {
		message = message[:300]
	}
	return message
}

// Unlock consumes the master password through the manager's documented
// non-interactive channel. It never enters argv or the parent environment.
func (b *LoginBackend) Unlock(master string) error {
	return b.UnlockSession(master, "")
}

// UnlockSession records the gateway session that owns the resulting token.
func (b *LoginBackend) UnlockSession(master, owner string) error {
	if b == nil || b.Name == "" || b.Prefix == "" || !b.needsUnlock {
		return errors.New("backend does not support unlock")
	}
	if master == "" {
		return errors.New("master password is required")
	}
	defer clear([]byte(master))
	binary, err := b.binary()
	if err != nil {
		return err
	}
	generation := BeginUnlock(b.Profile, b.Name)
	var stdout, stderr []byte
	var exitCode int
	if b.Name == "bitwarden" {
		env := b.childEnv("")
		env["HERMES_BW_MASTER"] = master
		stdout, stderr, exitCode, err = runManager(context.Background(), binary,
			[]string{"unlock", "--raw", "--nointeraction", "--passwordenv", "HERMES_BW_MASTER"}, env, nil)
	} else {
		args := []string{"signin", "--raw"}
		if account := managerString(b.Profile, b.Name, "account"); account != "" {
			args = append(args, "--account", account)
		}
		stdout, stderr, exitCode, err = runManager(context.Background(), binary, args, b.childEnv(""), []byte(master+"\n"))
	}
	if err != nil {
		return err
	}
	token := strings.TrimSpace(string(stdout))
	if exitCode != 0 || token == "" {
		detail := cleanManagerError(stderr, master)
		if detail == "" {
			detail = "no session token"
		}
		return fmt.Errorf("%s unlock failed: %s", b.DisplayName, detail)
	}
	if !StoreSessionToken(b.Profile, b.Name, token, owner, generation) {
		return fmt.Errorf("%s was locked while unlocking; try again", b.DisplayName)
	}
	return nil
}

func (b *LoginBackend) run(args ...string) (string, error) {
	if b == nil || b.Name == "" || b.Prefix == "" {
		return "", errors.New("unknown vault backend")
	}
	binary, err := b.binary()
	if err != nil {
		return "", err
	}
	serviceToken := ""
	if b.Name == "onepassword" {
		serviceToken = ProfileSecret(b.Profile, b.serviceTokenEnv())
	}
	token := ""
	if serviceToken == "" {
		token = SessionToken(b.Profile, b.Name)
		if token == "" {
			return "", ErrUnlockRequired
		}
	}
	stdout, stderr, exitCode, err := runManager(context.Background(), binary, args, b.childEnv(token), nil)
	if err != nil {
		return "", err
	}
	message := cleanManagerError(stderr, token, serviceToken)
	lower := strings.ToLower(message)
	authFailure := b.Name == "bitwarden" && (strings.Contains(lower, "locked") || strings.Contains(lower, "session")) ||
		b.Name == "onepassword" && serviceToken == "" && (strings.Contains(lower, "session") || strings.Contains(lower, "sign in") || strings.Contains(lower, "not signed in"))
	if authFailure {
		LockProfile(b.Profile, b.Name)
		return "", ErrUnlockRequired
	}
	if exitCode != 0 {
		return "", fmt.Errorf("%s command failed: %s", b.Name, message)
	}
	return string(stdout), nil
}

func (b *LoginBackend) ListItems() ([]map[string]any, error) {
	out := []map[string]any{}
	if b == nil || b.Name == "" || b.Prefix == "" {
		return out, errors.New("unknown vault backend")
	}
	if !b.IsUnlocked() {
		return out, nil
	}
	var raw string
	var err error
	if b.Name == "onepassword" {
		raw, err = b.run("item", "list", "--categories", "Login", "--format", "json")
	} else {
		raw, err = b.run("list", "items")
	}
	if errors.Is(err, ErrUnlockRequired) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if json.Unmarshal([]byte(raw), &rows) != nil {
		return nil, errors.New("password manager returned invalid login metadata")
	}
	b.itemVaults = map[string]string{}
	for _, row := range rows {
		var id, title, created, username string
		var urls []any
		if b.Name == "onepassword" {
			id, title, created = str(row["id"]), str(row["title"]), str(row["created_at"])
			username = strings.TrimSpace(str(row["additional_information"]))
			urls, _ = row["urls"].([]any)
			if vault, ok := row["vault"].(map[string]any); ok {
				b.itemVaults[id] = str(vault["id"])
			}
		} else {
			if intValue(row["type"]) != 1 {
				continue
			}
			id, title, created = str(row["id"]), str(row["name"]), str(row["creationDate"])
			if login, ok := row["login"].(map[string]any); ok {
				username = strings.TrimSpace(str(login["username"]))
				urls, _ = login["uris"].([]any)
			}
		}
		if id == "" {
			continue
		}
		origins := managerOrigins(urls, b.Name)
		if len(origins) == 0 {
			continue
		}
		meta := map[string]any{
			"id": b.Prefix + id, "kind": "login", "label": title, "origin": origins[0],
			"created_at": created, "allowed_origins": origins, "has_otp": false,
		}
		if meta["label"] == "" {
			meta["label"] = origins[0]
		}
		if username != "" {
			meta["identifier"], meta["identifier_type"] = username, "username"
		}
		out = append(out, meta)
	}
	return out, nil
}

func managerOrigins(urls []any, backend string) []string {
	bitwarden := backend == "bitwarden"
	out := []string{}
	for _, value := range urls {
		row, _ := value.(map[string]any)
		if row == nil {
			continue
		}
		if bitwarden && intValue(row["match"]) == 5 {
			continue
		}
		key := "href"
		if bitwarden {
			key = "uri"
		}
		origin, err := NormalizeOrigin(str(row[key]))
		if err != nil {
			continue
		}
		if !hasString(out, origin) {
			out = append(out, origin)
		}
	}
	web := []string{}
	for _, origin := range out {
		if strings.HasPrefix(origin, "https://") || strings.HasPrefix(origin, "http://") {
			web = append(web, origin)
		}
	}
	if len(web) > 0 {
		return web
	}
	if len(out) > 0 {
		return out[:1]
	}
	return nil
}

func (b *LoginBackend) GetMeta(handle string) (map[string]any, error) {
	if !b.Owns(handle) {
		return nil, ErrNotFound
	}
	if !b.IsUnlocked() {
		return nil, ErrUnlockRequired
	}
	items, err := b.ListItems()
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if str(item["id"]) == handle {
			return item, nil
		}
	}
	return nil, ErrNotFound
}

// LoginSnapshot freezes one manager listing for a fill. The metadata that
// proved the item's origins and the 1Password vault selector used to resolve
// its secret come from the same listing, so a later itemSelector call cannot
// silently re-list and bind the secret to a different item version.
type LoginSnapshot struct {
	backend  *LoginBackend
	handle   string
	meta     map[string]any
	selector []string
}

// Snapshot reads the manager's login metadata once and binds handle to that
// listing. It resolves no secret.
func (b *LoginBackend) Snapshot(handle string) (*LoginSnapshot, error) {
	if b == nil || !b.Owns(handle) {
		return nil, ErrNotFound
	}
	if !b.IsUnlocked() {
		return nil, ErrUnlockRequired
	}
	items, err := b.ListItems()
	if err != nil {
		return nil, err
	}
	var meta map[string]any
	for _, item := range items {
		if str(item["id"]) == handle {
			meta = item
			break
		}
	}
	if meta == nil {
		return nil, ErrNotFound
	}
	selectors := make(map[string]string, len(b.itemVaults))
	for id, vaultID := range b.itemVaults {
		selectors[id] = vaultID
	}
	id := strings.TrimPrefix(handle, b.Prefix)
	vaultID, listed := selectors[id]
	if b.Name == "onepassword" && !listed {
		return nil, fmt.Errorf("%s login not found; list logins again", b.DisplayName)
	}
	selector := []string{id}
	if vaultID != "" {
		selector = append(selector, "--vault", vaultID)
	}
	return &LoginSnapshot{backend: b, handle: handle, meta: meta, selector: selector}, nil
}

// Meta returns the metadata from the frozen listing.
func (s *LoginSnapshot) Meta() map[string]any {
	if s == nil {
		return nil
	}
	return s.meta
}

// ResolveSecret resolves the password for the frozen item without another
// metadata listing.
func (s *LoginSnapshot) ResolveSecret() (map[string]string, error) {
	if s == nil || s.backend == nil || !s.backend.Owns(s.handle) {
		return nil, ErrNotFound
	}
	if s.backend.Name == "onepassword" {
		raw, err := s.backend.run(append([]string{"item", "get"}, append(s.selector, "--fields", "label=password", "--reveal")...)...)
		if err != nil {
			return nil, err
		}
		return map[string]string{"password": strings.TrimRight(raw, "\r\n")}, nil
	}
	raw, err := s.backend.run("get", "password", strings.TrimPrefix(s.handle, s.backend.Prefix))
	if err != nil {
		return nil, err
	}
	return map[string]string{"password": strings.TrimRight(raw, "\r\n")}, nil
}

// ResolveOTP mints the current code for the frozen item without another
// metadata listing. A manager item without a code yields an empty string.
func (s *LoginSnapshot) ResolveOTP() (string, error) {
	if s == nil || s.backend == nil || !s.backend.Owns(s.handle) {
		return "", ErrNotFound
	}
	var raw string
	var err error
	if s.backend.Name == "onepassword" {
		raw, err = s.backend.run(append([]string{"item", "get"}, append(s.selector, "--otp")...)...)
	} else {
		raw, err = s.backend.run("get", "totp", strings.TrimPrefix(s.handle, s.backend.Prefix))
	}
	if err != nil {
		return "", nil
	}
	code := strings.TrimSpace(raw)
	if code == "" || strings.IndexFunc(code, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return "", nil
	}
	return code, nil
}

func (b *LoginBackend) itemSelector(handle string) ([]string, error) {
	id := strings.TrimPrefix(handle, b.Prefix)
	if _, ok := b.itemVaults[id]; !ok {
		if _, err := b.GetMeta(handle); err != nil {
			return nil, err
		}
	}
	vaultID, ok := b.itemVaults[id]
	if !ok {
		return nil, fmt.Errorf("%s login not found; list logins again", b.DisplayName)
	}
	selector := []string{id}
	if vaultID != "" {
		selector = append(selector, "--vault", vaultID)
	}
	return selector, nil
}

func (b *LoginBackend) ResolveSecret(handle string) (map[string]string, error) {
	if b == nil || !b.Owns(handle) {
		return nil, ErrNotFound
	}
	if b.Name == "onepassword" {
		selector, err := b.itemSelector(handle)
		if err != nil {
			return nil, err
		}
		raw, err := b.run(append([]string{"item", "get"}, append(selector, "--fields", "label=password", "--reveal")...)...)
		if err != nil {
			return nil, err
		}
		return map[string]string{"password": strings.TrimRight(raw, "\r\n")}, nil
	}
	raw, err := b.run("get", "password", strings.TrimPrefix(handle, b.Prefix))
	if err != nil {
		return nil, err
	}
	return map[string]string{"password": strings.TrimRight(raw, "\r\n")}, nil
}

func (b *LoginBackend) ResolveOTP(handle string) (string, error) {
	if b == nil || !b.Owns(handle) || !b.IsUnlocked() {
		return "", nil
	}
	var raw string
	var err error
	if b.Name == "onepassword" {
		var selector []string
		selector, err = b.itemSelector(handle)
		if err == nil {
			raw, err = b.run(append([]string{"item", "get"}, append(selector, "--otp")...)...)
		}
	} else {
		raw, err = b.run("get", "totp", strings.TrimPrefix(handle, b.Prefix))
	}
	if err != nil {
		return "", nil
	}
	code := strings.TrimSpace(raw)
	if code == "" || strings.IndexFunc(code, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return "", nil
	}
	return code, nil
}

func hasString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
