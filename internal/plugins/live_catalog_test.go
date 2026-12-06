package plugins

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"path/filepath"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func TestFetchLiveCatalogHTTPTestMock(t *testing.T) {
	ResetLiveFetchFailureForTest()
	t.Cleanup(func() {
		SetLiveCatalogURLForTest("")
		ResetLiveFetchFailureForTest()
	})
	home := t.TempDir()
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	payload := map[string]any{
		"entries": []any{
			map[string]any{
				"name": "catplug", "repo": "https://github.com/TESTONLY/catplug.git",
				"sha": sha, "tier": "community", "category": "tools",
				"description": "TESTONLY", "maintainer": "TESTONLY",
			},
		},
		"removed": []any{},
	}
	s := httpxtest.New(t)
	s.Handle("GET", "/docs/api/plugin-catalog.json", httpxtest.JSON(200, payload))
	SetLiveCatalogURLForTest(s.URL + "/docs/api/plugin-catalog.json")

	got := FetchLiveCatalog(home, true)
	if got == nil {
		t.Fatal("expected payload")
	}
	ents, _ := got["entries"].([]any)
	if len(ents) != 1 {
		t.Fatalf("entries=%v", got["entries"])
	}
	cache := LiveCachePath(home)
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	// TTL hit: no second request needed
	s.Handle("GET", "/docs/api/plugin-catalog.json", httpxtest.Status(500))
	again := FetchLiveCatalog(home, false)
	if again == nil || len(again["entries"].([]any)) != 1 {
		t.Fatalf("TTL cache miss: %v", again)
	}
}

func TestFetchLiveCatalogRedirectAllowlist(t *testing.T) {
	ResetLiveFetchFailureForTest()
	t.Cleanup(func() {
		SetLiveCatalogURLForTest("")
		ResetLiveFetchFailureForTest()
	})
	home := t.TempDir()
	s := httpxtest.New(t)
	// example.invalid is reserved and not in the catalog host allowlist.
	s.Handle("GET", "/start", httpxtest.Redirect(302, "http://example.invalid/evil"))
	SetLiveCatalogURLForTest(s.URL + "/start")
	if got := FetchLiveCatalog(home, true); got != nil {
		t.Fatalf("expected refuse off-host redirect, got %v", got)
	}
}

func TestFetchLiveCatalogSameHostRedirect(t *testing.T) {
	ResetLiveFetchFailureForTest()
	t.Cleanup(func() {
		SetLiveCatalogURLForTest("")
		ResetLiveFetchFailureForTest()
	})
	home := t.TempDir()
	sha := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	s := httpxtest.New(t)
	s.Handle("GET", "/start", httpxtest.Redirect(301, "/docs/api/plugin-catalog.json"))
	s.Handle("GET", "/docs/api/plugin-catalog.json", httpxtest.JSON(200, map[string]any{
		"entries": []any{map[string]any{
			"name": "x", "repo": "https://github.com/TESTONLY/x.git", "sha": sha,
			"tier": "community", "category": "tools",
		}},
		"removed": []any{},
	}))
	SetLiveCatalogURLForTest(s.URL + "/start")
	got := FetchLiveCatalog(home, true)
	if got == nil {
		t.Fatal("expected follow same-host redirect")
	}
}

func TestFindCatalogEntryFromLiveCache(t *testing.T) {
	ResetLiveFetchFailureForTest()
	t.Cleanup(func() {
		SetLiveCatalogURLForTest("")
		ResetLiveFetchFailureForTest()
		os.Unsetenv("HERMES_PLUGIN_CATALOG")
	})
	home := t.TempDir()
	sha := "cccccccccccccccccccccccccccccccccccccccc"
	payload := map[string]any{
		"entries": []any{map[string]any{
			"name": "catplug", "repo": "https://github.com/TESTONLY/catplug.git",
			"sha": sha, "tier": "community", "category": "tools",
			"description": "TESTONLY catplug", "maintainer": "TESTONLY",
		}},
		"removed": []any{},
	}
	raw, _ := json.Marshal(payload)
	os.MkdirAll(filepath.Join(home, "cache"), 0o755)
	os.WriteFile(LiveCachePath(home), raw, 0o644)
	// Point live URL at a dead mock so we never leave loopback; cache is fresh.
	s := httpxtest.New(t)
	s.Handle("GET", "/docs/api/plugin-catalog.json", httpxtest.Status(http.StatusServiceUnavailable))
	SetLiveCatalogURLForTest(s.URL + "/docs/api/plugin-catalog.json")

	e := FindCatalogEntryForUser(home, "catplug")
	if e == nil || e.Name != "catplug" || e.SHA != sha {
		t.Fatalf("got %#v", e)
	}
	if FindCatalogEntryForUser(home, "nosuch-catalog-plugin-xyz") != nil {
		t.Fatal("expected miss")
	}
}

func TestLoadCatalogLiveFallsBackToFixture(t *testing.T) {
	ResetLiveFetchFailureForTest()
	t.Cleanup(func() {
		SetLiveCatalogURLForTest("")
		ResetLiveFetchFailureForTest()
		os.Unsetenv("HERMES_PLUGIN_CATALOG")
	})
	home := t.TempDir()
	cat := t.TempDir()
	sha := "dddddddddddddddddddddddddddddddddddddddd"
	os.WriteFile(filepath.Join(cat, "fixtureplug.yaml"), []byte(
		"name: fixtureplug\nrepo: https://github.com/TESTONLY/fixtureplug.git\n"+
			"sha: "+sha+"\ntier: community\ncategory: tools\n"+
			"description: fixture\nmaintainer: TESTONLY\n"), 0o644)
	t.Setenv("HERMES_PLUGIN_CATALOG", cat)
	s := httpxtest.New(t)
	s.Handle("GET", "/x", httpxtest.Status(500))
	SetLiveCatalogURLForTest(s.URL + "/x")
	// Force failure window empty + no cache
	InvalidateLiveCache(home)
	entries := LoadCatalogLive(home)
	if len(entries) != 1 || entries[0].Name != "fixtureplug" {
		t.Fatalf("fallback got %#v", entries)
	}
}

func TestStaleLiveCacheClearsEntries(t *testing.T) {
	home := t.TempDir()
	cache := LiveCachePath(home)
	os.MkdirAll(filepath.Dir(cache), 0o755)
	os.WriteFile(cache, []byte(`{"entries":[{"name":"old"}],"removed":[{"name":"gone","reason":"x","date":"2020-01-01"}]}`), 0o644)
	past := liveNow().Add(-LiveCatalogMaxStale - time.Hour)
	os.Chtimes(cache, past, past)
	got := staleLiveCache(cache)
	ents, _ := got["entries"].([]any)
	if len(ents) != 0 {
		t.Fatalf("expected entries cleared, got %v", ents)
	}
	if got["removed"] == nil {
		t.Fatal("removed should remain")
	}
}

func TestCatalogAnnounceLineTypography(t *testing.T) {
	e := CatalogEntry{Name: "catplug", Tier: "community", SHA: "cb2b26d1aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	got := CatalogAnnounceLine(e)
	// Rich markup; after strip should contain name, tier brackets, pin short.
	if !strings.Contains(got, "catplug") || !strings.Contains(got, "community") || !strings.Contains(got, "pinned @ cb2b26d1") {
		t.Fatalf("%q", got)
	}
}
