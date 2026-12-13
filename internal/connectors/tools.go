package connectors

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const toolsTTL = 24 * time.Hour

type toolCache struct {
	ETag           string    `json:"etag"`
	ToolkitVersion string    `json:"toolkit_version"`
	Connector      string    `json:"connector"`
	Tools          []ToolRow `json:"tools"`
	FetchedAt      float64   `json:"fetched_at"`
}

type toolResponse struct {
	Connector      string    `json:"connector"`
	ToolkitVersion string    `json:"toolkitVersion"`
	ETag           string    `json:"etag"`
	Tools          []ToolRow `json:"tools"`
}

var toolFileMu sync.Mutex

// Tools reads the profile-local, member-partitioned cache and revalidates it
// with the Portal. No credential is written to the cache or its path.
func (c *Client) Tools(slug string, refresh bool) (ToolsListing, error) {
	if !SlugRe.MatchString(slug) {
		return ToolsListing{}, ErrInvalid
	}
	token := c.AuthorizationToken()
	if token == "" {
		return ToolsListing{}, ErrNoAuth
	}
	path := ""
	if subject := decodeSubject(token); subject != "" {
		path = c.toolsPath(slug, subject)
	}
	entry, hasCache := readToolCache(path)
	now := c.now()
	age := now.Sub(time.Unix(0, int64(entry.FetchedAt*1e9)))
	if hasCache && !refresh && age >= 0 && age < toolsTTL {
		return cachedTools(entry, "cache", false), nil
	}
	headers := http.Header{}
	if hasCache && entry.ETag != "" {
		headers.Set("If-None-Match", entry.ETag)
	}
	r, err := c.requestRaw("GET", c.Portal+"/api/v1/connectors/"+pathEscape(slug)+"/tools", nil, false, headers)
	if err != nil {
		var failure *Error
		if errors.As(err, &failure) && (failure.Code == "connector_not_found" || failure.Status == 404) {
			return ToolsListing{}, ErrInvalid
		}
		if hasCache && !IsAuth(err) {
			return cachedTools(entry, "cache", true), nil
		}
		return ToolsListing{}, err
	}
	if r.status == http.StatusNotModified {
		if !hasCache {
			return ToolsListing{}, ErrInvalid
		}
		entry.FetchedAt = float64(now.UnixNano()) / 1e9
		if path != "" {
			writeToolCache(path, entry)
		}
		return cachedTools(entry, "revalidated", false), nil
	}
	var doc toolResponse
	if decode(r.body, &doc) != nil || doc.Connector != slug || doc.ToolkitVersion == "" || doc.ETag == "" || doc.Tools == nil {
		return ToolsListing{}, ErrInvalid
	}
	for i := range doc.Tools {
		row := &doc.Tools[i]
		if row.Slug == "" || row.Name == "" || row.Description == "" || row.Hints == nil || row.Categories == nil {
			return ToolsListing{}, ErrInvalid
		}
		switch row.Facet {
		case "read", "write", "destructive", "unclassified":
		default:
			row.Facet = "unclassified"
		}
		for j := range row.Categories {
			row.Categories[j] = strings.ToLower(row.Categories[j])
		}
	}
	entry = toolCache{ETag: doc.ETag, ToolkitVersion: doc.ToolkitVersion, Connector: slug, Tools: doc.Tools, FetchedAt: float64(now.UnixNano()) / 1e9}
	if path != "" {
		writeToolCache(path, entry)
	}
	return cachedTools(entry, "network", false), nil
}

func (c *Client) toolsPath(slug, subject string) string {
	origin := sha256Hex(c.Portal)
	member := sha256Hex(subject)
	return filepath.Join(c.Home, "cache", "connectors", origin, member, slug+".json")
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

func readToolCache(path string) (toolCache, bool) {
	var entry toolCache
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &entry) != nil || entry.Connector == "" || entry.ToolkitVersion == "" || entry.Tools == nil {
		return toolCache{}, false
	}
	return entry, true
}

func writeToolCache(path string, entry toolCache) {
	toolFileMu.Lock()
	defer toolFileMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tools-*")
	if err != nil {
		return
	}
	name := tmp.Name()
	defer os.Remove(name)
	if tmp.Chmod(0600) != nil {
		_ = tmp.Close()
		return
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return
	}
	if tmp.Close() != nil || os.Rename(name, path) != nil {
		_ = tmp.Close()
	}
}

func cachedTools(entry toolCache, source string, stale bool) ToolsListing {
	return ToolsListing{Connector: entry.Connector, ToolkitVersion: entry.ToolkitVersion, ETag: entry.ETag, FetchedAt: entry.FetchedAt, Source: source, Stale: stale, Tools: entry.Tools}
}
