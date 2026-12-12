package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

const connectorSignIn = "Run `hermes auth upgrade` to sign in."

var errConnectorsUnavailable = errors.New("Connectors are not available. " + connectorSignIn)
var errConnectorSignIn = errors.New(connectorSignIn)
var errConnectorResponse = errors.New("Invalid response from the connector service.")

type connectorClient struct {
	ctx                    context.Context
	http                   *http.Client
	portal, gateway, token string
}

type connectorFailure struct {
	status int
	code   string
	wait   time.Duration
}

func (f *connectorFailure) Error() string {
	return fmt.Sprintf("Connector service request failed (HTTP %d).", f.status)
}

func connectorEnabled(value any) bool {
	switch x := value.(type) {
	case *pyval.Map:
		return connectorEnabled(x.M["enabled"])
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

func connectorGateway() string {
	if u := strings.TrimSpace(os.Getenv("CONNECTOR_GATEWAY_URL")); u != "" {
		return strings.TrimRight(u, "/")
	}
	scheme := cmp.Or(strings.TrimSpace(os.Getenv("TOOL_GATEWAY_SCHEME")), "https")
	domain := cmp.Or(strings.Trim(strings.TrimSpace(os.Getenv("TOOL_GATEWAY_DOMAIN")), "/"), "nousresearch.com")
	return scheme + "://connector-gateway." + domain
}

func newConnectorClient(ctx context.Context) (*connectorClient, error) {
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		return nil, errConnectorsUnavailable
	}
	v, _ := mget(subMap(cfg, "tools"), "connectors")
	if !connectorEnabled(v) {
		return nil, errConnectorsUnavailable
	}
	state, err := oauth.DefaultStore().ProviderState("nous")
	if err != nil {
		return nil, errConnectorsUnavailable
	}
	token := strings.TrimSpace(os.Getenv("TOOL_GATEWAY_USER_TOKEN"))
	if authString(state, "auth_method") != "anonymous" {
		if state == nil && token == "" {
			if !mbool(subMap(cfg, "nous"), "guest", true) {
				return nil, errConnectorsUnavailable
			}
		} else {
			claims := oauth.DecodeJWTClaims(cmp.Or(token, authString(state, "access_token")))
			if claims["managed_tools"] != true {
				return nil, errConnectorsUnavailable
			}
		}
	}
	portal := cmp.Or(strings.TrimSpace(os.Getenv("HERMES_PORTAL_BASE_URL")), strings.TrimSpace(os.Getenv("NOUS_PORTAL_BASE_URL")), authString(state, "portal_base_url"), authNousPortal)
	c := &connectorClient{ctx: ctx, http: authGrantClient(), portal: strings.TrimRight(portal, "/"), gateway: connectorGateway(), token: token}
	if !validRelayURL(c.portal) || !validRelayURL(c.gateway) || strings.ContainsAny(c.portal+c.gateway, "?#") {
		return nil, errConnectorsUnavailable
	}
	if c.token == "" {
		c.token = connectorHeldToken(state)
	}
	return c, nil
}

func connectorHeldToken(state *pyval.Map) string {
	for _, slot := range []*pyval.Map{state, subMap(state, "connectors_token")} {
		token := authString(slot, "access_token")
		if token == "" {
			continue
		}
		if expires, err := time.Parse(time.RFC3339, authString(slot, "expires_at")); err == nil && time.Until(expires) < 30*time.Second {
			continue
		}
		if exp, ok := oauth.DecodeJWTClaims(token)["exp"].(float64); ok && time.Until(time.Unix(int64(exp), 0)) < 30*time.Second {
			continue
		}
		return token
	}
	return ""
}

// Serialize identity creation and refresh with login/logout. A metadata read
// never creates an account. A list or connect may create a permitted guest.
func (c *connectorClient) authorize(create bool) error {
	if c.token != "" {
		return nil
	}
	store := oauth.DefaultStore()
	err := store.ProviderTx("nous", 15*time.Second, func(doc, state *pyval.Map, source string) error {
		if c.token = connectorHeldToken(state); c.token != "" {
			return nil
		}
		if state == nil {
			if !create {
				return errConnectorSignIn
			}
			var grant struct {
				Token  string
				UserID string `json:"user_id"`
				OrgID  string `json:"org_id"`
				TTL    int64  `json:"idle_ttl_days"`
			}
			req := map[string]any{}
			if flag := os.Getenv("HERMES_PREVIEW_FULL_CONNECTORS"); flag == "1" || flag == "true" || flag == "0" || flag == "false" {
				req["preview_full_connectors"] = flag == "1" || flag == "true"
			}
			if err := c.request("POST", c.portal+"/api/anonymous/create", req, &grant); err != nil || !strings.HasPrefix(grant.Token, "anon_") {
				return errors.New("Hosted connectors could not be set up. Try again shortly.")
			}
			state = peerObject("auth_method", "anonymous", "account_tier", "anonymous", "anon_token", grant.Token, "client_id", "nas-anonymous", "portal_base_url", c.portal, "user_id", grant.UserID, "org_id", grant.OrgID, "idle_ttl_days", grant.TTL)
			if err := store.SaveProviderStateToSource(doc, "nous", state, source); err != nil {
				return errConnectorSignIn
			}
		}
		if authString(state, "auth_method") == "anonymous" {
			anon := authString(state, "anon_token")
			if !strings.HasPrefix(anon, "anon_") {
				return errConnectorSignIn
			}
			var reply struct {
				AccessToken string `json:"access_token"`
				ExpiresIn   int64  `json:"expires_in"`
			}
			body := map[string]any{"token": anon, "purpose": "connectors", "client": map[string]any{"name": "hermes-agent-go", "surface": "cli", "platform": runtime.GOOS, "version": version.Version, "capabilities": []string{}}}
			if err := c.request("POST", c.portal+"/api/anonymous/token", body, &reply); err != nil || reply.AccessToken == "" {
				return errConnectorSignIn
			}
			c.token = reply.AccessToken
			if reply.ExpiresIn <= 0 || reply.ExpiresIn > 86400 {
				reply.ExpiresIn = 900
			}
			expires := time.Now().Add(time.Duration(reply.ExpiresIn) * time.Second)
			state.Set("connectors_token", peerObject("access_token", c.token, "expires_at", oauth.UTCNowZ(expires)))
		} else {
			rt := authString(state, "refresh_token")
			if rt == "" {
				return errConnectorSignIn
			}
			grant, err := oauth.RefreshForm(c.ctx, oauth.FormRefreshOpts{
				TokenURL: c.portal + "/api/oauth/token", RefreshToken: rt, ClientID: cmp.Or(authString(state, "client_id"), oauth.DefaultNousClientID), HTTP: c.http, Timeout: 15 * time.Second,
			})
			if err != nil || grant.AccessToken == "" {
				return errConnectorSignIn
			}
			c.token = grant.AccessToken
			state.Set("access_token", c.token)
			state.Set("expires_at", oauth.UTCNowZ(time.Now().Add(time.Duration(grant.ExpiresIn)*time.Second)))
			if grant.RefreshToken != "" {
				state.Set("refresh_token", grant.RefreshToken)
			}
		}
		return store.SaveProviderStateToSource(doc, "nous", state, source)
	})
	if err != nil && !errors.Is(err, errConnectorSignIn) && !strings.HasPrefix(err.Error(), "Hosted connectors could not") {
		return errConnectorSignIn
	}
	return err
}

func (c *connectorClient) request(method, endpoint string, body, result any) error {
	if !strings.HasPrefix(endpoint, c.portal+"/api/") && !strings.HasPrefix(endpoint, c.gateway+"/v1/connectors") {
		return errConnectorsUnavailable
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return errConnectorResponse
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(c.ctx, method, endpoint, rd)
	if err != nil {
		return errConnectorResponse
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "hermes-agent-go/"+version.Version)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.HasPrefix(endpoint, c.portal+"/api/anonymous/") {
		if k := os.Getenv("HERMES_ANON_API_SECRET"); k != "" {
			req.Header.Set("x-anonymous-api-secret", k)
		}
	} else {
		if c.token == "" {
			return errConnectorSignIn
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("Connector service unavailable.")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if err != nil || len(raw) > 4<<20 {
		return errConnectorResponse
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return errConnectorSignIn
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var detail struct {
			Code  string
			Error json.RawMessage
		}
		_ = json.Unmarshal(raw, &detail)
		if detail.Code == "" {
			var nested struct{ Code string }
			if json.Unmarshal(detail.Error, &nested) == nil {
				detail.Code = nested.Code
			} else {
				_ = json.Unmarshal(detail.Error, &detail.Code)
			}
		}
		delay, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		if delay < 1 {
			delay = 2
		}
		return &connectorFailure{resp.StatusCode, detail.Code, time.Duration(min(delay, 600)) * time.Second}
	}
	if json.Unmarshal(raw, result) != nil {
		return errConnectorResponse
	}
	return nil
}

func (c *connectorClient) public(text string) string {
	if c.token != "" {
		text = strings.ReplaceAll(text, c.token, "<redacted>")
	}
	return strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(peerDisplay(text))
}
