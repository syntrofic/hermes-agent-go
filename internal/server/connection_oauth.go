package server

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

type gatewayLogin struct {
	id, base, verifier, authorize, redirect string
	expires                                 time.Time
	exchanging                              bool
}

func gatewaySignInFailure(message string) error { return &gatewayStoreError{502, message} }

const gatewayLoginChanged = "The connection changed while signing in; sign in again."

func (g *gatewayLogin) view() gatewayRecord {
	return gatewayRecord{"ok": true, "authorizeUrl": g.authorize, "redirectUri": g.redirect, "expiresAt": g.expires.Unix()}
}

func (c *WebappConnections) pending(id, base string) *gatewayLogin {
	now := time.Now()
	var match *gatewayLogin
	for state, item := range c.flights {
		if !item.expires.After(now) {
			delete(c.flights, state)
			continue
		}
		if item.id == id && item.base == base {
			match = item
		}
	}
	return match
}

func (c *WebappConnections) cancel(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for state, item := range c.flights {
		if item.id == id {
			delete(c.flights, state)
		}
	}
}

func gatewayPublicIdentity(pair gatewayRecord, field string) string {
	value, _ := pair[field].(string)
	for _, k := range []string{"accessToken", "refreshToken"} {
		if secret := gatewayText(pair[k]); secret != "" && strings.Contains(value, secret) {
			return ""
		}
	}
	return value
}

func (c *WebappConnections) oauth(ctx context.Context, id, action string, body gatewayRecord) (gatewayRecord, error) {
	if action == "complete" {
		u, err := url.Parse(gatewayText(body["url"]))
		if err != nil || u.User != nil || strings.TrimRight(u.Path, "/") != WebappConnectionCallback {
			return nil, gatewaySignInFailure("That address is not a Hermes gateway sign-in redirect.")
		}
		return c.complete(ctx, id, u.Query())
	}
	if action == "sign-out" {
		c.cancel(id)
		if err := c.store.writeTokens(ctx, id, "", nil); err != nil {
			return nil, err
		}
		return gatewayRecord{"ok": true}, nil
	}
	row, err := c.store.entry(id)
	if err != nil {
		return nil, err
	}
	if row["authMode"] != "oauth" || (row["kind"] != "remote" && row["kind"] != "cloud") {
		return nil, fmt.Errorf(`"%s" does not sign in with OAuth.`, row["label"])
	}
	base, err := gatewayBase(row["url"])
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	item := c.pending(id, base)
	epoch := c.epoch
	c.mu.Unlock()
	if action == "oauth" {
		pair, err := c.store.tokens(row)
		if err != nil {
			return nil, err
		}
		expiry, _ := strconv.ParseInt(gatewayText(pair["expiresAt"]), 10, 64)
		return gatewayRecord{"ok": true, "signedIn": pair != nil, "provider": gatewayPublicIdentity(pair, "provider"), "userId": gatewayPublicIdentity(pair, "userId"), "expiresAt": expiry, "pending": item != nil}, nil
	}
	if item != nil {
		return item.view(), nil
	}
	host, port, err := net.SplitHostPort(c.addr)
	if err != nil || port == "" || port == "0" {
		return nil, &gatewayStoreError{503, "This gateway's listener has not bound a port yet."}
	}
	if host != "::1" {
		host = "127.0.0.1"
	}
	redirect := "http://" + net.JoinHostPort(host, port) + WebappConnectionCallback
	status, raw := c.request(ctx, base+"/api/status", gatewayRequestHeaders(row), nil)
	switch {
	case status == 0:
		return nil, gatewaySignInFailure("Could not reach the gateway.")
	case status != 200:
		return nil, gatewaySignInFailure(fmt.Sprintf("%s answered /api/status with %d.", base, status))
	case raw == nil:
		return nil, gatewaySignInFailure(base + " did not answer /api/status with JSON.")
	}
	flows, _ := raw["auth_flows"].([]any)
	supported := false
	for _, flow := range flows {
		if flow == "native_pkce" {
			supported = true
		}
	}
	if !supported {
		return nil, gatewaySignInFailure(base + " does not offer native sign-in (no interactive sign-in provider, or an older Hermes). Update that gateway or connect with a session token.")
	}
	verifier := oauth.PKCECodeVerifier(64)
	state := mintSessionToken()
	if state == "" {
		return nil, gatewaySignInFailure("Could not start gateway sign-in.")
	}
	q := url.Values{"code_challenge": {oauth.PKCECodeChallenge(verifier)}, "code_challenge_method": {"S256"}, "redirect_uri": {redirect}, "state": {state}}
	if p := gatewayText(body["provider"]); p != "" {
		q.Set("provider", p)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if epoch != c.epoch || ctx.Err() != nil {
		return nil, gatewaySignInFailure(gatewayLoginChanged)
	}
	if item = c.pending(id, base); item != nil {
		return item.view(), nil
	}
	if len(c.flights) >= 64 {
		return nil, gatewaySignInFailure("Too many sign-ins are in progress; finish or wait for one.")
	}
	item = &gatewayLogin{id: id, base: base, verifier: verifier, redirect: redirect, authorize: base + "/auth/native/authorize?" + q.Encode(), expires: time.Now().Add(10 * time.Minute)}
	c.flights[state] = item
	return item.view(), nil
}

func (c *WebappConnections) complete(ctx context.Context, id string, q url.Values) (gatewayRecord, error) {
	state := q.Get("state")
	c.mu.Lock()
	flow := c.flights[state]
	if flow == nil || flow.exchanging || !flow.expires.After(time.Now()) || len(q["state"]) != 1 {
		c.mu.Unlock()
		return nil, gatewaySignInFailure("This sign-in is unknown or expired. Start it again from Settings → Gateways.")
	}
	if id != "" && id != flow.id {
		c.mu.Unlock()
		return nil, errors.New("That redirect belongs to another connection's sign-in.")
	}
	flow.exchanging = true
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.flights, state); c.mu.Unlock() }()
	if q.Get("error") != "" {
		return nil, gatewaySignInFailure("The gateway refused the sign-in.")
	}
	code := q.Get("code")
	if code == "" || len(q["code"]) != 1 {
		return nil, gatewaySignInFailure("The sign-in redirect carried no authorization code.")
	}
	entry, err := c.store.entry(flow.id)
	if err != nil {
		return nil, gatewaySignInFailure(gatewayLoginChanged)
	}
	base, err := gatewayBase(entry["url"])
	if err != nil || base != flow.base || entry["authMode"] != "oauth" {
		return nil, gatewaySignInFailure(gatewayLoginChanged)
	}
	status, reply := c.request(ctx, base+"/auth/native/token", gatewayRequestHeaders(entry), gatewayRecord{"code": code, "code_verifier": flow.verifier})
	if status != 200 {
		return nil, gatewaySignInFailure(fmt.Sprintf("%s refused the sign-in code (%d).", base, status))
	}
	access, _ := reply["access_token"].(string)
	if access == "" {
		return nil, gatewaySignInFailure("The gateway's token response has no access token.")
	}
	expiry, _ := strconv.ParseFloat(gatewayText(reply["expires_at"]), 64)
	pair := gatewayRecord{"accessToken": access, "refreshToken": gatewayText(reply["refresh_token"]), "expiresAt": int64(expiry), "provider": gatewayText(reply["provider"]), "userId": gatewayText(reply["user_id"])}
	// Keep a single-use reservation until the commit. Browser sign-out,
	// registry edits and listener shutdown invalidate it even during exchange.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.flights[state] != flow || !flow.expires.After(time.Now()) {
		return nil, gatewaySignInFailure(gatewayLoginChanged)
	}
	if err := c.store.writeTokens(ctx, flow.id, base, pair); err != nil {
		return nil, gatewaySignInFailure(gatewayLoginChanged)
	}
	return gatewayRecord{"ok": true, "connectionId": flow.id, "provider": gatewayPublicIdentity(pair, "provider"), "userId": gatewayPublicIdentity(pair, "userId")}, nil
}

func (c *WebappConnections) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	title, body := "&#10003; Signed in", "You can close this tab and return to Hermes."
	if _, err := c.complete(r.Context(), "", r.URL.Query()); err != nil {
		title, body = "Sign-in failed", html.EscapeString(err.Error())
		w.WriteHeader(400)
	}
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>%s</title><body style="font:15px system-ui;margin:3rem;text-align:center"><h2>%s</h2><p>%s</p>`, title, title, body)
}
