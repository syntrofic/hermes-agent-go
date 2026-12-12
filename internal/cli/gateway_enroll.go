package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() { Register("gateway enroll", cmdGatewayEnroll) }

var ambientTokenShape = regexp.MustCompile(`^([A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+){2,}|[A-Za-z0-9_-]{32,})$`)

func validRelayURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || u.Hostname() == "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}

func relayIdentity(client *http.Client, cfg *pyval.Map) (string, error) {
	readConfig := strings.TrimSpace(os.Getenv("GATEWAY_RELAY_IDP_TOKEN_URL")) == ""
	get := func(k string) string {
		v := strings.TrimSpace(os.Getenv("GATEWAY_RELAY_IDP_" + strings.ToUpper(k)))
		if v == "" && readConfig {
			v = setupValue(cfg, "gateway.idp."+k, "")
		}
		return v
	}
	endpoint, id, secret, scope := get("token_url"), get("client_id"), get("client_secret"), get("scope")
	if endpoint == "" {
		cred, err := oauth.ResolveRuntimeCredentials("nous", oauth.RuntimeOpts{HTTP: client})
		if err != nil || cred.APIKey == "" {
			var ae *oauth.AuthError
			if errors.As(err, &ae) && !ae.ReloginRequired {
				return "", errors.New("Could not resolve a Nous Portal access token.")
			}
			return "", errors.New("You're not logged into Nous Portal.\n  Run `hermes setup` (or `hermes auth add nous`) first, then retry.")
		}
		return cred.APIKey, nil
	}
	if !validRelayURL(endpoint) {
		return "", errors.New("Invalid gateway.idp.token_url. Use HTTPS or a loopback endpoint.")
	}
	if (id == "") != (secret == "") {
		missing := "client_id"
		if id != "" {
			missing = "client_secret"
		}
		return "", fmt.Errorf("Could not resolve a caller-identity token: gateway.idp.token_url is configured with a partial client credential (%s missing). Configure both client_id and client_secret for the OAuth2 client_credentials grant, or neither to treat token_url as an ambient token endpoint (plain GET returning the token).", missing)
	}
	method := "GET"
	var data io.Reader
	if id != "" {
		method = "POST"
		params := url.Values{"grant_type": {"client_credentials"}, "client_id": {id}, "client_secret": {secret}}
		if scope != "" {
			params.Set("scope", scope)
		}
		data = strings.NewReader(params.Encode())
	}
	req, err := http.NewRequest(method, endpoint, data)
	if err != nil {
		return "", errors.New("Invalid gateway.idp.token_url.")
	}
	if id == "" {
		req.Header.Set("Accept", "application/json, text/plain")
	} else {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("Could not reach the caller-identity provider.")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("Caller-identity provider returned HTTP %d.", res.StatusCode)
	}
	dataRaw, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if err != nil {
		return "", errors.New("Could not read the caller-identity response.")
	}
	token := strings.TrimSpace(string(dataRaw))
	if id == "" && ambientTokenShape.MatchString(token) {
		return token, nil
	}
	var obj struct {
		Token string `json:"access_token"`
	}
	if json.Unmarshal(dataRaw, &obj) != nil || strings.TrimSpace(obj.Token) == "" {
		return "", errors.New("Could not resolve a caller-identity token: no access_token in identity response.")
	}
	return strings.TrimSpace(obj.Token), nil
}

type relayEnrollment struct {
	Secret      string `json:"secret"`
	DeliveryKey string `json:"deliveryKey"`
	GatewayID   string `json:"gatewayId"`
	Tenant      string `json:"tenant"`
}

func postRelayEnrollment(client *http.Client, base, access, enroll, id string) (result relayEnrollment, err error) {
	body, _ := json.Marshal(map[string]string{"enrollmentToken": enroll, "gatewayId": id})
	req, err := http.NewRequest("POST", base+"/relay/enroll", bytes.NewReader(body))
	if err != nil {
		return result, errors.New("Invalid connector URL.")
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return result, errors.New("Could not reach the connector.")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 401:
		return result, errors.New("Connector rejected the caller identity (401). Your Nous Portal token could not be verified — try `hermes auth add nous` and retry.")
	case 403:
		return result, errors.New("Enrollment token invalid, expired, already used, or tenant mismatch (403).")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return result, fmt.Errorf("Connector returned HTTP %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if err != nil || json.Unmarshal(raw, &result) != nil || strings.TrimSpace(result.Secret) == "" {
		return result, errors.New("Connector returned an unexpected response (no secret).")
	}
	if result.GatewayID == "" {
		result.GatewayID = id
	}
	return result, nil
}

type relaySetting struct {
	name, value string
	secret      bool
}

// A partial write would leave the old gateway ID paired with a new secret.
// Stage the complete file beside the original, then replace it in one rename.
func saveRelaySettings(settings []relaySetting) error {
	if err := home.EnsureSkeleton(); err != nil {
		return err
	}
	path := home.EnvPath()
	existing, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if existing != nil && !existing.Mode().IsRegular() {
		return errors.New("invalid .env file")
	}
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".relay-env-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(old)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	for _, v := range settings {
		if v.value == "" {
			continue
		}
		if strings.ContainsAny(v.value, "\r\n\x00") {
			return errors.New("invalid credential")
		}
		if err := dotenv.Save(tmp.Name(), v.name, v.value); err != nil {
			return err
		}
	}
	check := dotenv.ParseFile(tmp.Name())
	for _, v := range settings {
		if v.value != "" && check[v.name] != v.value {
			return errors.New("unrepresentable credential")
		}
	}
	if err := os.Chmod(tmp.Name(), 0600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func cmdGatewayEnroll(c *Ctx) int {
	fail := func(s string) int { fmt.Fprintln(c.Stdout, "✗ "+s); return 1 }
	if setupManagedSystem() != "" {
		return fail("`hermes gateway enroll` is not available in a managed/hosted install.\n  The relay gateway secret is provisioned by the hosting platform.")
	}
	token := strings.TrimSpace(strArg(c, "token"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GATEWAY_RELAY_ENROLL_TOKEN"))
	}
	if token == "" {
		return fail("No enrollment token. Pass --token <token> (or set GATEWAY_RELAY_ENROLL_TOKEN).\n  The connector mints this single-use token when your tenant's route is provisioned; it is delivered with your gateway config.")
	}
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		return fail("Failed to load gateway configuration.")
	}
	explicit := strings.TrimRight(strings.TrimSpace(strArg(c, "connector_url")), "/")
	wake := strings.TrimRight(strings.TrimSpace(strArg(c, "wake_url")), "/")
	base := explicit
	if base == "" {
		base = sendEnv("GATEWAY_RELAY_URL")
	}
	if base == "" {
		base = setupValue(cfg, "gateway.relay_url", "")
	}
	if base == "" {
		return fail("No connector URL. Pass --connector-url <url> (or set GATEWAY_RELAY_URL / gateway.relay_url in config.yaml).")
	}
	base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/relay")
	if strings.HasPrefix(base, "ws://") || strings.HasPrefix(base, "wss://") {
		base = "http" + base[2:]
	}
	if !validRelayURL(base) || strings.Contains(base, "?") || wake != "" && !validRelayURL(wake) {
		return fail("Invalid connector or wake URL. Use HTTPS or a loopback endpoint.")
	}
	id := strings.TrimSpace(strArg(c, "gateway_id"))
	if id == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "hermes"
		}
		id = "gw-" + host
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	access, err := relayIdentity(client, cfg)
	if err != nil {
		return fail(err.Error())
	}
	result, err := postRelayEnrollment(client, base, access, token, id)
	if err != nil {
		return fail("Enrollment failed: " + err.Error())
	}
	settings := []relaySetting{{"GATEWAY_RELAY_ID", result.GatewayID, false}, {"GATEWAY_RELAY_SECRET", result.Secret, true}, {"GATEWAY_RELAY_DELIVERY_KEY", result.DeliveryKey, true}}
	if explicit != "" {
		settings = append(settings, relaySetting{"GATEWAY_RELAY_URL", explicit, false})
	}
	if wake != "" {
		settings = append(settings, relaySetting{"GATEWAY_RELAY_WAKE_URL", wake, false})
	}
	if err := saveRelaySettings(settings); err != nil {
		return fail("Failed to save relay credentials to .env.")
	}
	public := func(text string) string {
		for _, secret := range []string{token, access, result.Secret, result.DeliveryKey} {
			if secret != "" {
				text = strings.ReplaceAll(text, secret, "<hidden>")
			}
		}
		if before, _, ok := strings.Cut(text, "?"); ok {
			text = before + "?<hidden>"
		}
		return peerDisplay(text)
	}
	fmt.Fprintf(c.Stdout, "✓ Enrolled gateway \"%s\"", public(result.GatewayID))
	if result.Tenant != "" {
		fmt.Fprintf(c.Stdout, " for tenant %s", public(result.Tenant))
	}
	fmt.Fprintf(c.Stdout, "\n\n  Wrote to %s:\n", home.EnvPath())
	for _, v := range settings {
		shown := public(v.value)
		if v.secret {
			shown = "<hidden>"
		}
		fmt.Fprintf(c.Stdout, "    %s=%s\n", v.name, shown)
	}
	fmt.Fprintln(c.Stdout)
	if (explicit != "" || wake != "") && cronServedByMultiplexer(gateway.ActiveProfileName()) {
		fmt.Fprintln(c.Stdout, "  ⚠ This profile is a SECONDARY profile of a multiplexed gateway.\n    GATEWAY_RELAY_URL / GATEWAY_RELAY_WAKE_URL are process-level\n    deployment settings: the gateway reads them from the process\n    environment (or the default profile's .env), not from this\n    profile's .env. Set them in the environment the gateway process\n    is launched with, or enroll from the default profile. The\n    relay credentials written above are valid either way.")
	} else {
		fmt.Fprintln(c.Stdout, "  The gateway now authenticates its relay WS upgrade with the per-gateway\n  secret and verifies signed inbound deliveries with the tenant delivery\n  key. Restart the gateway to pick up the new env.")
	}
	return 0
}
