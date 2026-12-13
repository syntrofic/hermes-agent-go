// Package connectors implements the hosted connector Portal and Gateway clients
// used by both the CLI and the TUI gateway. A Client is bound to one profile.
package connectors

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

var (
	ErrUnavailable = errors.New("connectors are not available")
	ErrNoAuth      = errors.New("connectors authentication required")
	ErrInvalid     = errors.New("invalid connector response")
)

// Error is a sanitized HTTP failure. Vendor bodies and credentials never enter
// its message; callers map Code and Status to the public RPC refusal vocabulary.
type Error struct {
	Code       string
	Status     int
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	return fmt.Sprintf("connector service request failed (HTTP %d)", e.Status)
}

type Config struct {
	Home, Root string
	Portal     string
	Gateway    string
	Token      string
	HTTP       *http.Client
	Now        func() time.Time
	Surface    string
}

func NewClient(ctx context.Context, home, root string) (*Client, error) {
	cfg, err := config.LoadForProfileEdit(filepath.Join(home, "config.yaml"))
	if err != nil {
		return nil, ErrUnavailable
	}
	if !enabled(nested(cfg, "tools", "connectors")) {
		return nil, ErrUnavailable
	}
	c := &Client{ctx: ctx, Config: Config{Home: home, Root: root, Surface: "desktop", Now: time.Now}}
	c.HTTP = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if home != "" && filepath.Base(filepath.Dir(home)) == "profiles" {
		root = filepath.Dir(filepath.Dir(home))
	}
	c.Root = root
	store := oauth.StoreAt(home, root)
	doc, err := store.Load()
	if err != nil {
		return nil, ErrUnavailable
	}
	state, _ := store.ProviderStateWithSource(doc, "nous")
	c.store, c.state = store, state
	c.guestAllowed = truthy(nested(cfg, "nous", "guest"), true)
	if stringAt(state, "auth_method") == "anonymous" && !c.guestAllowed {
		c.state = nil
	}
	portal := cmp.Or(c.env("HERMES_PORTAL_BASE_URL"), c.env("NOUS_PORTAL_BASE_URL"), stringAt(state, "portal_base_url"), oauth.DefaultNousPortalURL)
	gateway := c.env("CONNECTOR_GATEWAY_URL")
	if gateway == "" {
		scheme := cmp.Or(c.env("TOOL_GATEWAY_SCHEME"), "https")
		domain := cmp.Or(strings.Trim(c.env("TOOL_GATEWAY_DOMAIN"), "/"), "nousresearch.com")
		gateway = scheme + "://connector-gateway." + domain
	}
	c.Portal, c.Gateway = strings.TrimRight(portal, "/"), strings.TrimRight(gateway, "/")
	if !validHTTPURL(c.Portal) || !validHTTPURL(c.Gateway) {
		return nil, ErrUnavailable
	}
	c.Token = strings.TrimSpace(c.env("TOOL_GATEWAY_USER_TOKEN"))
	return c, nil
}

type Client struct {
	Config
	ctx          context.Context
	store        *oauth.Store
	state        *pyval.Map
	guestAllowed bool
}

func (c *Client) env(key string) string {
	if c.Home != "" {
		if v, ok := dotenv.ParseFile(filepath.Join(c.Home, ".env"))[key]; ok {
			return strings.TrimSpace(v)
		}
	}
	if c.Home != "" && filepath.Base(filepath.Dir(c.Home)) == "profiles" {
		return ""
	}
	return strings.TrimSpace(os.Getenv(key))
}

// PassiveAuthorize refreshes an existing token without creating a guest.
// It reports whether the profile had an identity before refresh.
func (c *Client) PassiveAuthorize() (bool, error) {
	if c.Token != "" {
		return true, nil
	}
	hadIdentity := c.state != nil && (stringAt(c.state, "auth_method") == "anonymous" || stringAt(c.state, "refresh_token") != "" || stringAt(nestedMap(c.state, "connectors_token"), "access_token") != "")
	if err := c.Authorize(false); err != nil {
		return hadIdentity, err
	}
	return c.HasToken(), nil
}

func truthy(v any, fallback bool) bool {
	if v == nil {
		return fallback
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "false", "0", "no", "off", "":
			return false
		}
	case int64:
		return x != 0
	case float64:
		return x != 0
	}
	return true
}

func enabled(v any) bool {
	if m, ok := v.(*pyval.Map); ok {
		return truthy(m.M["enabled"], true)
	}
	return truthy(v, true)
}

func nested(cfg *pyval.Map, path ...string) any {
	var cur any = cfg
	for _, key := range path {
		m, ok := cur.(*pyval.Map)
		if !ok || m == nil {
			return nil
		}
		cur = m.M[key]
	}
	return cur
}

func stringAt(m *pyval.Map, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m.M[key].(string)
	return strings.TrimSpace(s)
}

func validHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}

func ValidConnectURL(raw string) bool { return validHTTPURL(raw) }

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Available mirrors connectors_available: no network and no identity creation.
func (c *Client) Available() bool {
	if c.state == nil {
		return c.guestAllowed || c.Token != ""
	}
	if c.Token != "" {
		return true
	}
	if stringAt(c.state, "auth_method") == "anonymous" {
		return c.guestAllowed
	}
	for _, token := range []string{stringAt(c.state, "access_token"), stringAt(c.state, "refresh_token"), stringAt(c.state, "api_key"), stringAt(nestedMap(c.state, "connectors_token"), "access_token")} {
		if claims := oauth.DecodeJWTClaims(token); claims["managed_tools"] == true {
			return true
		}
	}
	return false
}

func nestedMap(m *pyval.Map, key string) *pyval.Map {
	if m == nil {
		return nil
	}
	out, _ := m.M[key].(*pyval.Map)
	return out
}

func (c *Client) HasToken() bool { return c.Token != "" || c.heldToken(c.state) != "" }

func (c *Client) heldToken(state *pyval.Map) string {
	for _, slot := range []*pyval.Map{state, nestedMap(state, "connectors_token")} {
		token := stringAt(slot, "access_token")
		if token == "" {
			continue
		}
		if expires, err := time.Parse(time.RFC3339, stringAt(slot, "expires_at")); err == nil && c.now().Add(30*time.Second).After(expires) {
			continue
		}
		if exp, ok := oauth.DecodeJWTClaims(token)["exp"].(float64); ok && c.now().Add(30*time.Second).After(time.Unix(int64(exp), 0)) {
			continue
		}
		return token
	}
	return ""
}

// Authorize resolves a bearer without creating an identity unless create is
// true. It never changes the active inference provider.
func (c *Client) Authorize(create bool) error {
	if c.Token != "" {
		return nil
	}
	err := c.store.ProviderTx("nous", 15*time.Second, func(doc, state *pyval.Map, source string) error {
		if c.Token = c.heldToken(state); c.Token != "" {
			return nil
		}
		if state == nil {
			if !create || !c.guestAllowed {
				return ErrNoAuth
			}
			var grant struct {
				Token  string `json:"token"`
				UserID string `json:"user_id"`
				OrgID  string `json:"org_id"`
				TTL    int64  `json:"idle_ttl_days"`
			}
			req := map[string]any{}
			if flag := c.env("HERMES_PREVIEW_FULL_CONNECTORS"); flag == "1" || flag == "true" || flag == "0" || flag == "false" {
				req["preview_full_connectors"] = flag == "1" || flag == "true"
			}
			if err := c.request(http.MethodPost, c.Portal+"/api/anonymous/create", req, &grant, true); err != nil || !strings.HasPrefix(grant.Token, "anon_") {
				return errors.New("hosted connectors could not be set up")
			}
			state = pyval.NewMap()
			for k, v := range map[string]any{"auth_method": "anonymous", "account_tier": "anonymous", "anon_token": grant.Token, "client_id": "nas-anonymous", "portal_base_url": c.Portal, "user_id": grant.UserID, "org_id": grant.OrgID, "idle_ttl_days": grant.TTL} {
				state.Set(k, v)
			}
		}
		if stringAt(state, "auth_method") == "anonymous" {
			anon := stringAt(state, "anon_token")
			if !strings.HasPrefix(anon, "anon_") || !c.guestAllowed {
				return ErrNoAuth
			}
			var reply struct {
				AccessToken string `json:"access_token"`
				ExpiresIn   int64  `json:"expires_in"`
			}
			body := map[string]any{"token": anon, "purpose": "connectors", "client": map[string]any{"name": "hermes-agent-go", "surface": c.Surface, "platform": runtime.GOOS, "version": version.Version, "capabilities": []string{}}}
			if err := c.request(http.MethodPost, c.Portal+"/api/anonymous/token", body, &reply, true); err != nil || reply.AccessToken == "" {
				return ErrNoAuth
			}
			c.Token = reply.AccessToken
			if reply.ExpiresIn <= 0 || reply.ExpiresIn > 86400 {
				reply.ExpiresIn = 900
			}
			child := pyval.NewMap()
			child.Set("access_token", c.Token)
			child.Set("expires_at", oauth.UTCNowZ(c.now().Add(time.Duration(reply.ExpiresIn)*time.Second)))
			state.Set("connectors_token", child)
		} else {
			refresh := stringAt(state, "refresh_token")
			if refresh == "" {
				return ErrNoAuth
			}
			grant, err := oauth.RefreshForm(c.ctx, oauth.FormRefreshOpts{TokenURL: c.Portal + "/api/oauth/token", RefreshToken: refresh, ClientID: cmp.Or(stringAt(state, "client_id"), oauth.DefaultNousClientID), HTTP: c.HTTP, Timeout: 15 * time.Second})
			if err != nil || grant.AccessToken == "" {
				return ErrNoAuth
			}
			c.Token = grant.AccessToken
			state.Set("access_token", c.Token)
			state.Set("expires_at", oauth.UTCNowZ(c.now().Add(time.Duration(grant.ExpiresIn)*time.Second)))
			if grant.RefreshToken != "" {
				state.Set("refresh_token", grant.RefreshToken)
			}
		}
		return c.store.SaveProviderStateToSource(doc, "nous", state, source)
	})
	if err != nil && !errors.Is(err, ErrNoAuth) {
		return ErrNoAuth
	}
	return err
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func (c *Client) request(method, endpoint string, body, result any, public bool) error {
	r, err := c.requestRaw(method, endpoint, body, public, nil)
	if err != nil {
		return err
	}
	if result == nil || r.status == http.StatusNotModified {
		return nil
	}
	if len(bytes.TrimSpace(r.body)) == 0 || json.Unmarshal(r.body, result) != nil {
		return ErrInvalid
	}
	return nil
}

func (c *Client) requestRaw(method, endpoint string, body any, public bool, headers http.Header) (reply, error) {
	if !strings.HasPrefix(endpoint, c.Portal+"/api/") && !strings.HasPrefix(endpoint, c.Gateway+"/v1/connectors") {
		return reply{}, ErrUnavailable
	}
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return reply{}, ErrInvalid
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(c.ctx, method, endpoint, rd)
	if err != nil {
		return reply{}, ErrInvalid
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "hermes-agent/"+version.Version+" ("+cmp.Or(c.Surface, "desktop")+"; "+runtime.GOOS+")")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, values := range headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	if !public {
		if c.Token == "" {
			return reply{}, ErrNoAuth
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
	} else if key := c.env("HERMES_ANON_API_SECRET"); key != "" {
		req.Header.Set("x-anonymous-api-secret", key)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return reply{}, &Error{Code: "TRANSPORT_ERROR"}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if err != nil || len(raw) > 4<<20 {
		return reply{}, ErrInvalid
	}
	r := reply{status: resp.StatusCode, header: resp.Header.Clone(), body: raw}
	if resp.StatusCode != http.StatusNotModified && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return reply{}, parseHTTPError(r)
	}
	return r, nil
}

func parseHTTPError(r reply) error {
	code := fmt.Sprintf("HTTP_%d", r.status)
	var doc struct {
		Code  string          `json:"code"`
		Error json.RawMessage `json:"error"`
	}
	_ = json.Unmarshal(r.body, &doc)
	if doc.Code != "" {
		code = doc.Code
	} else if len(doc.Error) > 0 {
		var nested struct{ Code string }
		if json.Unmarshal(doc.Error, &nested) == nil && nested.Code != "" {
			code = nested.Code
		} else if json.Unmarshal(doc.Error, &code) != nil {
			code = fmt.Sprintf("HTTP_%d", r.status)
		}
	}
	wait := 2 * time.Second
	if raw := r.header.Get("Retry-After"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			wait = time.Duration(min(n, 600)) * time.Second
		}
	}
	return &Error{Code: code, Status: r.status, RetryAfter: wait}
}

func statusError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

func IsAuth(err error) bool {
	e := statusError(err)
	return e != nil && (e.Status == 401 || e.Status == 403 || e.Code == "invalid_token" || e.Code == "INVALID_TOKEN" || e.Code == "NO_TOKEN")
}

// AuthorizationToken is used only to partition the on-disk tools cache. It is
// never included in a response or an error.
func (c *Client) AuthorizationToken() string {
	if c.Token != "" {
		return c.Token
	}
	return c.heldToken(c.state)
}

func decodeSubject(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct{ Sub string }
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	return claims.Sub
}
