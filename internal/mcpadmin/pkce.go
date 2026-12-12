package mcpadmin

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

func noise(size int) string {
	b := make([]byte, size)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func loopback(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}
func endpoint(raw string, local bool) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && !(local && u.Scheme == "http" && loopback(u.Hostname()))) || (!local && loopback(u.Hostname())) {
		return nil, errors.New("invalid MCP OAuth endpoint")
	}
	return u, nil
}
func origin(u *url.URL) string { return u.Scheme + "://" + u.Host }

type pkce struct {
	name, resource, state, verifier, redirect       string
	issuer, tokenEndpoint, clientID, secret, method string
	requireIssuer                                   bool
}

func oauthJSON(ctx context.Context, endpoint, body, kind string, basic *pkce) (Response, error) {
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}
	req, e := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(body))
	if e != nil {
		return nil, errors.New("invalid OAuth endpoint")
	}
	req.Header.Set("Accept", "application/json")
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	if basic != nil {
		req.SetBasicAuth(basic.clientID, basic.secret)
	}
	// No redirects, including the 307/308 cases where a form body or client
	// credentials might otherwise follow an untrusted Location header.
	client := http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return nil, errors.New("MCP OAuth network request failed")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("MCP OAuth request failed (HTTP %d)", res.StatusCode)
	}
	data, e := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	var out Response
	if e != nil || len(data) > 1<<20 || json.Unmarshal(data, &out) != nil || out == nil {
		return nil, errors.New("invalid MCP OAuth response")
	}
	return out, nil
}

func (p *pkce) metadata(ctx context.Context) (Response, error) {
	u, e := endpoint(p.resource, true)
	if e != nil {
		return nil, e
	}
	local := loopback(u.Hostname())
	var issuers []string
	for _, suffix := range []string{u.EscapedPath(), ""} {
		data, err := oauthJSON(ctx, origin(u)+"/.well-known/oauth-protected-resource"+suffix, "", "", nil)
		if err != nil {
			continue
		}
		if audience := txt(data["resource"]); audience != "" && strings.TrimRight(audience, "/") != strings.TrimRight(p.resource, "/") {
			return nil, errors.New("OAuth protected resource mismatch")
		}
		values, _ := data["authorization_servers"].([]any)
		for _, v := range values {
			if txt(v) != "" {
				issuers = append(issuers, txt(v))
			}
		}
		if len(issuers) > 0 {
			break
		}
	}
	if len(issuers) == 0 {
		issuers = []string{origin(u)}
	}
	for _, issuer := range issuers {
		as, err := endpoint(issuer, local)
		if err != nil || as.RawQuery != "" {
			continue
		}
		path := strings.TrimRight(as.EscapedPath(), "/")
		for _, suffix := range []string{"/.well-known/oauth-authorization-server" + path, "/.well-known/openid-configuration" + path, path + "/.well-known/openid-configuration"} {
			d, err := oauthJSON(ctx, origin(as)+suffix, "", "", nil)
			if err != nil {
				continue
			}
			if strings.TrimRight(txt(d["issuer"]), "/") != strings.TrimRight(issuer, "/") {
				return nil, errors.New("OAuth issuer mismatch")
			}
			if methods, ok := d["code_challenge_methods_supported"].([]any); ok && !slices.Contains(methods, any("S256")) {
				return nil, errors.New("OAuth server does not support S256 PKCE")
			}
			for _, key := range []string{"authorization_endpoint", "token_endpoint", "registration_endpoint"} {
				if key == "registration_endpoint" && txt(d[key]) == "" {
					continue
				}
				target, e := endpoint(txt(d[key]), local)
				if e != nil || !strings.EqualFold(origin(target), origin(as)) {
					return nil, errors.New("invalid OAuth issuer endpoint")
				}
			}
			p.issuer, p.tokenEndpoint = txt(d["issuer"]), txt(d["token_endpoint"])
			p.requireIssuer = d["authorization_response_iss_parameter_supported"] == true
			return d, nil
		}
	}
	return nil, errors.New("No OAuth authorization server metadata found")
}

func (p *pkce) prepare(ctx context.Context, oauth Response, env func(string) string) (string, error) {
	meta, e := p.metadata(ctx)
	if e != nil {
		return "", e
	}
	resolve := func(key string) string { return mcp.Interpolate(mcp.Server{Command: txt(oauth[key])}, env).Command }
	p.clientID, p.secret, p.method = resolve("client_id"), resolve("client_secret"), txt(oauth["token_endpoint_auth_method"])
	if strings.Contains(p.clientID, "$"+"{") || strings.Contains(p.secret, "$"+"{") {
		return "", errors.New("unresolved OAuth client configuration")
	}
	if p.clientID == "" {
		endpoint := txt(meta["registration_endpoint"])
		if endpoint == "" {
			return "", errors.New("OAuth requires a manually registered client_id")
		}
		registration, _ := json.Marshal(Response{"client_name": "Hermes Agent", "redirect_uris": []string{p.redirect}, "token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
		created, err := oauthJSON(ctx, endpoint, string(registration), "application/json", nil)
		if err != nil {
			return "", err
		}
		p.clientID, p.secret, p.method = txt(created["client_id"]), txt(created["client_secret"]), txt(created["token_endpoint_auth_method"])
		if p.clientID == "" {
			return "", errors.New("OAuth registration returned no client_id")
		}
	}
	if p.secret != "" && p.method == "" {
		methods, _ := meta["token_endpoint_auth_methods_supported"].([]any)
		p.method = "client_secret_basic"
		if !slices.Contains(methods, any(p.method)) && slices.Contains(methods, any("client_secret_post")) {
			p.method = "client_secret_post"
		}
	}
	target, _ := url.Parse(txt(meta["authorization_endpoint"]))
	q := target.Query()
	hash := sha256.Sum256([]byte(p.verifier))
	for k, v := range map[string]string{"response_type": "code", "client_id": p.clientID, "redirect_uri": p.redirect, "state": p.state, "code_challenge": base64.RawURLEncoding.EncodeToString(hash[:]), "code_challenge_method": "S256", "resource": p.resource} {
		q.Set(k, v)
	}
	if scope := txt(oauth["scope"]); scope != "" {
		q.Set("scope", scope)
	}
	target.RawQuery = q.Encode()
	return target.String(), nil
}

func (p *pkce) exchange(ctx context.Context, code string) (Response, error) {
	data := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {p.redirect}, "client_id": {p.clientID}, "code_verifier": {p.verifier}, "resource": {p.resource}}
	var basic *pkce
	if p.secret != "" {
		switch p.method {
		case "client_secret_post":
			data.Set("client_secret", p.secret)
		case "client_secret_basic":
			basic = p
			data.Del("client_id")
		case "none":
		default:
			return nil, errors.New("unsupported OAuth client authentication")
		}
	}
	tokens, e := oauthJSON(ctx, p.tokenEndpoint, data.Encode(), "application/x-www-form-urlencoded", basic)
	if e != nil {
		return nil, e
	}
	tok := txt(tokens["access_token"])
	if tok == "" || bytes.ContainsAny([]byte(tok), "\r\n") || tokens["error"] != nil {
		return nil, errors.New("MCP OAuth returned no usable token")
	}
	if kind := txt(tokens["token_type"]); kind != "" && !strings.EqualFold(kind, "bearer") {
		return nil, errors.New("unsupported OAuth token type")
	}
	tokens["hermes_resource"], tokens["hermes_server"] = p.resource, p.name
	return tokens, nil
}
