package cron

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	_ "crypto/sha256"
	_ "crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

type fireJWTHeader struct{ Alg, Kid string }
type fireJWK struct{ Kty, Alg, Use, Kid, N, E, Crv, X, Y string }

var fireBase64 = base64.RawURLEncoding.Strict()

func jwkNumber(value string) *big.Int {
	b, e := fireBase64.DecodeString(value)
	if e != nil || len(b) > 1024 {
		return new(big.Int)
	}
	return new(big.Int).SetBytes(b)
}
func (k fireJWK) key() any {
	switch k.Kty {
	case "RSA":
		n, e := jwkNumber(k.N), jwkNumber(k.E)
		if e.BitLen() <= 31 && n.BitLen() >= 2048 {
			return &rsa.PublicKey{N: n, E: int(e.Int64())}
		}
	case "EC":
		curve := map[string]elliptic.Curve{"P-256": elliptic.P256(), "P-384": elliptic.P384()}[k.Crv]
		x, y := jwkNumber(k.X), jwkNumber(k.Y)
		if curve != nil && curve.IsOnCurve(x, y) {
			return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}
		}
	}
	return nil
}

func fireSigningKey(ctx context.Context, source string, h fireJWTHeader) any {
	if block, _ := pem.Decode([]byte(source)); block != nil {
		key, e := x509.ParsePKIXPublicKey(block.Bytes)
		if e == nil {
			return key
		}
		rsaKey, e := x509.ParsePKCS1PublicKey(block.Bytes)
		if e == nil {
			return rsaKey
		}
		return nil
	}
	// Only an administrator-configured root URL may supply keys. Never use a
	// token header for key discovery and never send the bearer during discovery.
	u, e := url.Parse(source)
	if e != nil || u.User != nil || u.Hostname() == "" || h.Kid == "" {
		return nil
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil
	}
	client := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, "GET", source, nil)
	if e != nil {
		return nil
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil
	}
	defer resp.Body.Close()
	var jwks struct{ Keys []fireJWK }
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&jwks) != nil {
		return nil
	}
	for _, k := range jwks.Keys {
		if k.Kid == h.Kid && (k.Use == "" || k.Use == "sig") && (k.Alg == "" || k.Alg == h.Alg) {
			return k.key()
		}
	}
	return nil
}

func validAudience(got any, want string) bool {
	if s, ok := got.(string); ok {
		return s == want
	}
	list, ok := got.([]any)
	if !ok {
		return false
	}
	found := false
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return false
		}
		found = found || s == want
	}
	return found
}

// VerifyFireToken checks authentication at both the public HTTP boundary and
// the private scheduler socket. A named profile cannot choose its own trust key.
func VerifyFireToken(ctx context.Context, dir, token string) bool {
	if len(token) == 0 || len(token) > 16384 {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	header, e := fireBase64.DecodeString(parts[0])
	var h fireJWTHeader
	if e != nil || json.Unmarshal(header, &h) != nil {
		return false
	}
	hash := map[string]crypto.Hash{"RS256": crypto.SHA256, "RS384": crypto.SHA384, "RS512": crypto.SHA512, "ES256": crypto.SHA256, "ES384": crypto.SHA384}[h.Alg]
	if hash == 0 {
		return false
	}
	sig, e := fireBase64.DecodeString(parts[2])
	if e != nil {
		return false
	}
	path := filepath.Join(home.RootForEnvHome(dir, dir), "config.yaml")
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return false
	}
	cfg, e := config.Load(path)
	if e != nil {
		return false
	}
	get := func(key string) string {
		v, _ := config.GetNested(cfg, []string{"cron", "chronos", key})
		s, _ := v.(string)
		return strings.TrimSpace(s)
	}
	audience, source, issuer := get("expected_audience"), get("nas_jwks_url"), get("portal_url")
	if audience == "" || source == "" {
		return false
	}
	d := hash.New()
	io.WriteString(d, parts[0]+"."+parts[1])
	digest := d.Sum(nil)
	switch key := fireSigningKey(ctx, source, h).(type) {
	case *rsa.PublicKey:
		if !strings.HasPrefix(h.Alg, "RS") || key.N.BitLen() < 2048 || rsa.VerifyPKCS1v15(key, hash, digest, sig) != nil {
			return false
		}
	case *ecdsa.PublicKey:
		n := hash.Size()
		if !strings.HasPrefix(h.Alg, "ES") || key.Curve.Params().BitSize != n*8 || len(sig) != 2*n || !ecdsa.Verify(key, digest, new(big.Int).SetBytes(sig[:n]), new(big.Int).SetBytes(sig[n:])) {
			return false
		}
	default:
		return false
	}
	payload, e := fireBase64.DecodeString(parts[1])
	var claims map[string]any
	if e != nil || json.Unmarshal(payload, &claims) != nil {
		return false
	}
	if claims["purpose"] != "cron_fire" || !validAudience(claims["aud"], audience) || issuer != "" && claims["iss"] != issuer {
		return false
	}
	now := float64(time.Now().Unix())
	if exp, ok := claims["exp"].(float64); !ok || exp <= now-30 {
		return false
	}
	for _, k := range []string{"nbf", "iat"} {
		if v, ok := claims[k]; ok {
			if n, ok := v.(float64); !ok || n > now+30 {
				return false
			}
		}
	}
	return true
}
