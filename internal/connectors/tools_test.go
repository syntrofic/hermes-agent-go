package connectors

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestToolsCacheRevalidationAndStaleFallback(t *testing.T) {
	var requests atomic.Int32
	var fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` && !fail.Load() {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprint(w, `{"code":"unavailable"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"connector":"gmail","toolkitVersion":"1","etag":"\"v1\"","tools":[{"slug":"list","name":"List","description":"List mail","facet":"read","hints":[],"categories":["MAIL"],"noAuth":false,"deprecated":false}]}`)
	}))
	defer server.Close()
	home := t.TempDir()
	client := directClient(t, server.URL, server.URL, opaqueToken("member-a"))
	client.Home = home
	first, err := client.Tools("gmail", false)
	if err != nil || first.Source != "network" || first.Tools[0].Categories[0] != "mail" {
		t.Fatalf("first tools = %#v, %v", first, err)
	}
	second, err := client.Tools("gmail", false)
	if err != nil || second.Source != "cache" || requests.Load() != 1 {
		t.Fatalf("cached tools = %#v, %v, requests=%d", second, err, requests.Load())
	}
	client.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	revalidated, err := client.Tools("gmail", false)
	if err != nil || revalidated.Source != "revalidated" || requests.Load() != 2 {
		t.Fatalf("revalidated tools = %#v, %v, requests=%d", revalidated, err, requests.Load())
	}
	fail.Store(true)
	stale, err := client.Tools("gmail", true)
	if err != nil || !stale.Stale || stale.Source != "cache" {
		t.Fatalf("stale tools = %#v, %v", stale, err)
	}
	path := client.toolsPath("gmail", "member-a")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("cache permissions = %v, %v", info, err)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "member-a") {
		t.Fatal("cache contains member identity")
	}
}

func TestToolsOpaqueTokenNeverUsesSharedCache(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"connector":"gmail","toolkitVersion":"1","etag":"\"v1\"","tools":[]}`)
	}))
	defer server.Close()
	client := directClient(t, server.URL, server.URL, "opaque-token")
	for i := 0; i < 2; i++ {
		listing, err := client.Tools("gmail", false)
		if err != nil || listing.Source != "network" {
			t.Fatalf("opaque tools = %#v, %v", listing, err)
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("opaque requests = %d", requests.Load())
	}
	if _, err := os.Stat(filepath.Join(client.Home, "cache", "connectors")); !os.IsNotExist(err) {
		t.Fatalf("opaque cache exists: %v", err)
	}
}

func TestToolsCacheSeparatesMembers(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"connector":"gmail","toolkitVersion":"1","etag":"\"v1\"","tools":[]}`)
	}))
	defer server.Close()
	home := t.TempDir()
	firstClient := directClient(t, server.URL, server.URL, opaqueToken("member-a"))
	firstClient.Home = home
	secondClient := directClient(t, server.URL, server.URL, opaqueToken("member-b"))
	secondClient.Home = home
	for _, client := range []*Client{firstClient, secondClient, firstClient, secondClient} {
		if _, err := client.Tools("gmail", false); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("member cache requests = %d", requests.Load())
	}
	if firstClient.toolsPath("gmail", "member-a") == secondClient.toolsPath("gmail", "member-b") {
		t.Fatal("different members share a cache path")
	}
}
