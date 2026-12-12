package cli

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/server"
	"golang.org/x/crypto/scrypt"
	"golang.org/x/term"
)

var basicOverrides = []string{"HERMES_DASHBOARD_BASIC_AUTH_USERNAME", "HERMES_DASHBOARD_BASIC_AUTH_PASSWORD", "HERMES_DASHBOARD_BASIC_AUTH_PASSWORD_HASH"}

func dashboardPasswordInput(c *Ctx) ([]byte, int) {
	invalid := func(msg string) ([]byte, int) {
		fmt.Fprintln(c.Stderr, "✗ "+msg+"; nothing was changed.")
		return nil, 2
	}
	var password []byte
	if boolArg(c, "password_stdin") {
		if stdinIsTTY(c.Stdin) {
			return invalid("--password-stdin reads a pipe or a file, and standard input is a terminal that would show the password: run without --password-stdin to type it at a hidden prompt")
		}
		line, err := bufio.NewReader(io.LimitReader(c.Stdin, 1027)).ReadBytes('\n')
		if err != nil && err != io.EOF {
			return invalid("Could not read the password")
		}
		if bytes.HasSuffix(line, []byte("\r\n")) {
			line = line[:len(line)-2]
		} else {
			line = bytes.TrimSuffix(line, []byte("\n"))
		}
		password = line
	} else {
		if !stdinIsTTY(c.Stdin) || !stdoutIsTTY(c.Stdout) {
			fmt.Fprintln(c.Stderr, "✗ No terminal to ask for the password: pass --password-stdin and write it to standard input.")
			return nil, 2
		}
		prompt := func(label string) ([]byte, error) {
			fmt.Fprint(c.Stderr, label)
			b, e := term.ReadPassword(int(c.Stdin.(*os.File).Fd()))
			fmt.Fprintln(c.Stderr)
			return b, e
		}
		var err error
		password, err = prompt("  Password: ")
		if err != nil {
			fmt.Fprintln(c.Stderr, "  Cancelled.")
			return nil, 1
		}
		confirm, err := prompt("  Confirm password: ")
		defer clear(confirm)
		if err != nil {
			fmt.Fprintln(c.Stderr, "  Cancelled.")
			return nil, 1
		}
		if !bytes.Equal(password, confirm) {
			return invalid("Passwords don't match")
		}
	}
	if len(password) == 0 {
		return invalid("Empty password")
	}
	if len(password) > 1024 {
		return invalid("The password is longer than 1024 bytes")
	}
	if !utf8.Valid(password) {
		return invalid("The password on standard input is not UTF-8 text")
	}
	return password, 0
}

func cmdDashboardPassword(c *Ctx) int {
	fail := func(text string) int { fmt.Fprintln(c.Stderr, "✗ "+text); return 1 }
	if setupManagedSystem() != "" {
		return fail("Cannot set the dashboard password on a managed install.")
	}
	path := home.ConfigPath()
	cfg, err := config.LoadForSave(path)
	if err != nil {
		return fail("Could not read config.yaml; nothing was changed.")
	}
	env, err := os.ReadFile(home.EnvPath())
	if err != nil && !os.IsNotExist(err) || !utf8.Valid(env) {
		return fail("Could not safely read .env; nothing was changed.")
	}
	user := strings.TrimSpace(strArg(c, "username"))
	if user == "" {
		user = strings.TrimSpace(dotenv.Parse(string(env))[basicOverrides[0]])
	}
	get := func(k string) string {
		v, _ := config.GetNested(cfg, []string{"dashboard", "basic_auth", k})
		s, _ := v.(string)
		return strings.TrimSpace(s)
	}
	if user == "" {
		user = get("username")
	}
	if user == "" {
		user = "admin"
	}
	if strings.ContainsFunc(user, unicode.IsSpace) {
		fmt.Fprintln(c.Stderr, "✗ The username cannot contain spaces.")
		return 2
	}
	password, rc := dashboardPasswordInput(c)
	if rc != 0 {
		return rc
	}
	defer clear(password)
	raw, err := config.LoadUser(path)
	if err != nil {
		return fail("Could not read config.yaml; nothing was changed.")
	}
	for _, key := range []string{"username", "password", "password_hash", "secret"} {
		v, _ := config.GetNested(raw, []string{"dashboard", "basic_auth", key})
		if config.IsKeyManaged("dashboard.basic_auth."+key) || config.IsEnvReference(fmt.Sprint(v)) {
			return fail("dashboard.basic_auth." + key + " is managed or references the environment; nothing was changed.")
		}
	}
	saved, removed := dotenv.WithoutAssignments(string(env), basicOverrides)
	salt := make([]byte, 16)
	rand.Read(salt)
	dk, err := scrypt.Key(password, salt, 16384, 8, 1, 32)
	if err != nil {
		return fail("Could not hash password.")
	}
	hash := "scrypt$16384$8$1$" + base64.StdEncoding.EncodeToString(salt) + "$" + base64.StdEncoding.EncodeToString(dk)
	values := map[string]string{"username": user, "password_hash": hash, "password": ""}
	created := get("secret") == ""
	if created {
		b := make([]byte, 32)
		rand.Read(b)
		values["secret"] = base64.RawURLEncoding.EncodeToString(b)
	}
	for _, k := range []string{"username", "password_hash", "password", "secret"} {
		if value, ok := values[k]; ok {
			if err = config.SetNested(cfg, "dashboard.basic_auth."+k, value); err != nil {
				return fail("Invalid dashboard.basic_auth configuration.")
			}
		}
	}
	reenabled := false
	if disabled, ok := config.GetNested(cfg, []string{"plugins", "disabled"}); ok {
		if previous, ok := disabled.([]any); ok {
			keep := slices.DeleteFunc(slices.Clone(previous), func(item any) bool { return item == "basic" || item == "dashboard_auth/basic" })
			if len(keep) != len(previous) {
				if config.IsKeyManaged("plugins.disabled") {
					return fail("The basic plugin is disabled by managed configuration.")
				}
				reenabled = true
				if err = config.SetNested(cfg, "plugins.disabled", keep); err != nil {
					return fail("Could not re-enable the basic plugin.")
				}
			}
		}
	}
	if err = config.SaveConfig(path, cfg); err != nil {
		return fail("Failed to write config.yaml.")
	}
	if len(removed) > 0 {
		now, e := os.ReadFile(home.EnvPath())
		if e != nil || !bytes.Equal(now, env) || dotenv.WriteLines(home.EnvPath(), []string{saved}, true) != nil {
			return fail("config.yaml was updated, but the .env overrides could not be cleared.")
		}
	}
	fmt.Fprintf(c.Stdout, "✓ Dashboard sign-in set for user '%s' (config.yaml, dashboard.basic_auth: a password hash, never the password).\n", user)
	if created {
		fmt.Fprintln(c.Stdout, "  Created a signing secret (dashboard.basic_auth.secret) so sign-ins survive a restart.")
	}
	if reenabled {
		fmt.Fprintln(c.Stdout, "  Re-enabled the bundled 'basic' auth plugin (it was in plugins.disabled).")
	}
	if len(removed) > 0 {
		fmt.Fprintf(c.Stdout, "  Removed %s from .env: it overrode config.yaml.\n", strings.Join(removed, ", "))
	}
	for _, key := range basicOverrides {
		if os.Getenv(key) != "" {
			fmt.Fprintf(c.Stdout, "  ⚠ %s is set in the environment and overrides config.yaml.\n", key)
		}
	}
	fmt.Fprintln(c.Stdout, "  Loopback access uses a local session token. Restart any running listeners to load the new configuration.")
	return 0
}

func cmdDashboardRegister(c *Ctx) int {
	fail := func(text string) int { fmt.Fprintln(c.Stdout, "✗ "+text); return 1 }
	if setupManagedSystem() != "" {
		return fail("`hermes dashboard register` is not available in a managed/hosted install.\n  The dashboard OAuth client is provisioned by the hosting platform.")
	}
	store := oauth.DefaultStore()
	state, err := store.ProviderState("nous")
	if err != nil || state == nil {
		return fail("You're not logged into Nous Portal.\n  Run `hermes setup` (or `hermes auth add nous`) first, then retry.")
	}
	issuer := strings.TrimRight(authString(state, "portal_base_url"), "/")
	if issuer == "" {
		issuer = oauth.DefaultNousPortalURL
	}
	target := strings.TrimRight(strings.TrimSpace(strArg(c, "portal_url")), "/")
	if target == "" {
		target = strings.TrimRight(strings.TrimSpace(os.Getenv("HERMES_DASHBOARD_PORTAL_URL")), "/")
	}
	explicit := target != ""
	if !explicit {
		target = issuer
	}
	u, e := url.Parse(target)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && server.IsLoopbackHost(u.Hostname()))) || target != issuer {
		return fail("Registration failed: the portal URL must be the signed-in account's issuer.")
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	creds, e := oauth.ResolveRuntimeCredentials("nous", oauth.RuntimeOpts{Store: store, HTTP: client})
	if e != nil || creds.APIKey == "" {
		return fail("You're not logged into Nous Portal.\n  Run `hermes setup` (or `hermes auth add nous`) first, then retry.")
	}
	const key = "HERMES_DASHBOARD_OAUTH_CLIENT_ID"
	values := dotenv.ParseFile(home.EnvPath())
	old := strings.TrimSpace(values[key])
	name, redirect := strArg(c, "name"), strArg(c, "redirect_uri")
	if name == "" && old == "" {
		name = randomDashboardName()
	}
	fields := map[string]string{}
	for k, v := range map[string]string{"name": name, "client_id": old, "custom_redirect_uri": redirect} {
		if v != "" {
			fields[k] = v
		}
	}
	b, _ := json.Marshal(fields)
	req, err := http.NewRequest("POST", target+"/api/oauth/self-hosted-client", bytes.NewReader(b))
	if err != nil {
		return fail("Registration failed: invalid portal URL.")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+creds.APIKey)
	resp, e := client.Do(req)
	if e != nil {
		return fail("Registration failed: could not reach Nous Portal.")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 {
		return fail("Registration failed: Nous Portal rejected the access token (401). Try `hermes auth add nous` to re-authenticate.")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail(fmt.Sprintf("Registration failed: Portal returned HTTP %d", resp.StatusCode))
	}
	var result struct {
		ID   string `json:"client_id"`
		Name string `json:"name"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil || result.ID == "" || strings.ContainsAny(result.ID, "\r\n") || strings.Contains(result.ID, creds.APIKey) {
		return fail("Registration failed: Portal returned an unexpected response (no client_id).")
	}
	verb := "Registered"
	if old == result.ID {
		verb = "Updated"
	}
	if result.Name != "" && !strings.Contains(result.Name, creds.APIKey) {
		name = result.Name
	}
	fmt.Fprintf(c.Stdout, "✓ %s dashboard %q\n", verb, name)
	if err = dotenv.Save(home.EnvPath(), key, result.ID); err != nil {
		return fail("Failed to write " + key + " to .env.")
	}
	fmt.Fprintf(c.Stdout, "\n  Wrote to %s:\n    %s=%s\n", home.EnvPath(), key, result.ID)
	save := func(key, value string) {
		if values[key] != value && dotenv.Save(home.EnvPath(), key, value) == nil {
			fmt.Fprintf(c.Stdout, "    %s=%s\n", key, value)
		}
	}
	if explicit || target != oauth.DefaultNousPortalURL && values["HERMES_DASHBOARD_PORTAL_URL"] == "" {
		save("HERMES_DASHBOARD_PORTAL_URL", target)
	}
	if dest, e := url.Parse(redirect); e == nil && dest.User == nil && dest.Host != "" && (dest.Scheme == "http" || dest.Scheme == "https") {
		save("HERMES_DASHBOARD_PUBLIC_URL", dest.Scheme+"://"+dest.Host)
	}
	fmt.Fprintf(c.Stdout, "\n  Manage or revoke this dashboard at %s/local-dashboards\n", target)
	return 0
}
func randomDashboardName() string {
	var seed [2]byte
	rand.Read(seed[:])
	adj := []string{"amber", "bold", "brave", "bright", "calm", "clever", "cosmic", "crisp", "dreamy", "eager", "electric", "fancy", "gentle", "golden", "happy", "hidden", "jolly", "keen", "lively", "lucid", "lunar", "mellow", "merry", "mighty", "nimble", "noble", "polished", "quiet", "quirky", "rapid", "serene", "sharp", "shiny", "silent", "snappy", "solar", "spry", "stellar", "sunny", "swift", "tidy", "vivid", "vibrant", "witty", "zesty"}
	noun := []string{"albatross", "antelope", "badger", "beacon", "comet", "condor", "cypress", "dolphin", "ember", "falcon", "ferret", "galaxy", "glacier", "harbor", "heron", "ibex", "jaguar", "kestrel", "lantern", "lynx", "meadow", "nebula", "ocelot", "orchid", "otter", "panther", "petrel", "quasar", "raven", "reef", "sparrow", "summit", "tundra", "vortex", "walrus", "willow", "yarrow", "kepler", "tesla", "curie", "hopper", "turing", "lovelace"}
	return adj[int(seed[0])%len(adj)] + "_" + noun[int(seed[1])%len(noun)]
}
