package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func mapToPy(m map[string]any) *pyval.Map {
	out := pyval.NewMap()
	// Stable key order for readable goldens.
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out.Set(k, coercePy(m[k]))
	}
	return out
}

func coercePy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return mapToPy(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = coercePy(e)
		}
		return out
	default:
		return v
	}
}

// SafeTokenFilename is official tools.mcp.oauth._safe_filename.
func SafeTokenFilename(name string) string {
	re := regexp.MustCompile(`[^\w\-]`)
	s := re.ReplaceAllString(name, "_")
	s = strings.Trim(s, "_")
	if len(s) > 128 {
		s = s[:128]
	}
	if s == "" {
		return "default"
	}
	return s
}

// TokenDir is official _get_token_dir: HERMES_HOME/mcp-tokens/.
func TokenDir() string {
	return filepath.Join(home.Dir(), "mcp-tokens")
}

// TokenStorage is official HermesTokenStorage (mcp-tokens/<safe>.json + siblings).
type TokenStorage struct {
	ServerName  string // sanitized filename stem
	BoundIssuer string
	dir         string
}

// NewTokenStorage builds storage for a logical MCP server name.
func NewTokenStorage(serverName string) *TokenStorage {
	return &TokenStorage{ServerName: SafeTokenFilename(serverName)}
}

// TokenStorageAt never falls back to another profile during a concurrent login.
func TokenStorageAt(dir, serverName string) *TokenStorage {
	return &TokenStorage{ServerName: SafeTokenFilename(serverName), dir: filepath.Join(dir, "mcp-tokens")}
}

func (t *TokenStorage) path(suffix string) string {
	if t.dir != "" {
		return filepath.Join(t.dir, t.ServerName+suffix)
	}
	return filepath.Join(TokenDir(), t.ServerName+suffix)
}

// TokensPath is <safe>.json.
func (t *TokenStorage) TokensPath() string { return t.path(".json") }

// ClientInfoPath is <safe>.client.json.
func (t *TokenStorage) ClientInfoPath() string { return t.path(".client.json") }

// MetaPath is <safe>.meta.json.
func (t *TokenStorage) MetaPath() string { return t.path(".meta.json") }

func (t *TokenStorage) cimdRejectedPath() string { return t.path(".cimd-off") }

// HasCachedTokens is official has_cached_tokens: token file exists (may be expired).
func (t *TokenStorage) HasCachedTokens() bool {
	_, err := os.Stat(t.TokensPath())
	return err == nil
}

// Remove deletes OAuth state; keepMetadata spares .meta.json (official remove).
func (t *TokenStorage) Remove(keepMetadata bool) {
	paths := []string{t.TokensPath(), t.ClientInfoPath(), t.cimdRejectedPath()}
	if !keepMetadata {
		paths = append(paths, t.MetaPath())
	}
	for _, p := range paths {
		_ = os.Remove(p)
	}
}

// WriteTokens persists an OAuth token payload (adds expires_at from expires_in when present).
func (t *TokenStorage) WriteTokens(payload map[string]any) error {
	out := map[string]any{}
	for k, v := range payload {
		out[k] = v
	}
	if ei, ok := out["expires_in"]; ok && ei != nil {
		switch n := ei.(type) {
		case int:
			out["expires_at"] = float64(time.Now().Unix()) + float64(n)
		case int64:
			out["expires_at"] = float64(time.Now().Unix()) + float64(n)
		case float64:
			out["expires_at"] = float64(time.Now().Unix()) + n
		case json.Number:
			if f, err := n.Float64(); err == nil {
				out["expires_at"] = float64(time.Now().Unix()) + f
			}
		}
	}
	if t.BoundIssuer != "" {
		out["hermes_issuer"] = t.BoundIssuer
	}
	return oauth.SavePrivateJSON(t.TokensPath(), mapToPy(out))
}

// WriteClientInfo persists client registration info.
func (t *TokenStorage) WriteClientInfo(payload map[string]any) error {
	return oauth.SavePrivateJSON(t.ClientInfoPath(), mapToPy(payload))
}

// WriteMeta persists OAuth authorization-server metadata.
func (t *TokenStorage) WriteMeta(payload map[string]any) error {
	return oauth.SavePrivateJSON(t.MetaPath(), mapToPy(payload))
}

// ReadAccessToken returns the access_token from disk, or "".
func (t *TokenStorage) ReadAccessToken() string {
	b, err := os.ReadFile(t.TokensPath())
	if err != nil {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	if v, ok := m["access_token"]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}
