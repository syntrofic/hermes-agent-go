package plugins

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckProvenancedLocalPreBranches(t *testing.T) {
	// needs_trusting short-circuits before fetch
	r := CheckProvenanced(LocalProvenance{
		Name: "testonly-trust", Klass: ProvenanceGit,
		Row:              map[string]any{"update_url": "https://a.example/feed.yml", "revision": "abc"},
		HasClaimedURL:    true,
		ClaimedUpdateURL: "https://b.example/feed.yml",
	}, CheckProvenancedOpts{
		Fetch: func(string) (string, error) { t.Fatal("must not fetch"); return "", nil },
	})
	if r.NeedsTrusting == "" || !strings.Contains(r.NeedsTrusting, "mismatch") {
		t.Fatalf("%+v", r)
	}

	// pinned short-circuit
	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-pin", Klass: ProvenanceGit,
		Row: map[string]any{"pinned": true, "revision": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	}, CheckProvenancedOpts{})
	if r.UpdateAvailable == nil || *r.UpdateAvailable || !strings.HasPrefix(r.Reason, "pinned @") {
		t.Fatalf("%+v", r)
	}

	// manual
	r = CheckProvenanced(LocalProvenance{Name: "m", Klass: ProvenanceManual}, CheckProvenancedOpts{})
	if r.Reason != "no provenance; not auto-updatable" {
		t.Fatalf("%q", r.Reason)
	}
}

func TestCheckProvenancedInjectedFeed(t *testing.T) {
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sha2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	prov := LocalProvenance{
		Name: "testonly-feed", Klass: ProvenanceGit,
		Row: map[string]any{
			"update_url": "https://example.com/TESTONLY-feed.yml",
			"revision":   sha,
		},
		HasClaimedURL:    true,
		ClaimedUpdateURL: "https://example.com/TESTONLY-feed.yml",
	}

	// git sha compare
	r := CheckProvenanced(prov, CheckProvenancedOpts{
		Fetch: func(url string) (string, error) {
			if url != "https://example.com/TESTONLY-feed.yml" {
				t.Fatalf("url %s", url)
			}
			return "version: \"1.0.0\"\nartifacts:\n  git: " + sha2 + "\n", nil
		},
	})
	if r.Latest != sha2 || r.UpdateAvailable == nil || !*r.UpdateAvailable {
		t.Fatalf("%+v", r)
	}

	// same sha → up to date
	r = CheckProvenanced(prov, CheckProvenancedOpts{
		Fetch: func(string) (string, error) {
			return "version: \"1.0.0\"\nartifacts:\n  git: " + sha + "\n", nil
		},
	})
	if r.UpdateAvailable == nil || *r.UpdateAvailable {
		t.Fatalf("%+v", r)
	}

	// feed sha but install has no full sha
	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-nosh", Klass: ProvenanceGit,
		Row: map[string]any{
			"update_url": "https://example.com/TESTONLY-feed.yml",
			"revision":   "short",
		},
		HasClaimedURL: true, ClaimedUpdateURL: "https://example.com/TESTONLY-feed.yml",
	}, CheckProvenancedOpts{
		Fetch: func(string) (string, error) {
			return "version: \"1.0.0\"\nartifacts:\n  git: " + sha2 + "\n", nil
		},
	})
	if r.Reason != "feed declares a git sha but the install records no full revision sha to compare" {
		t.Fatalf("%q", r.Reason)
	}

	// semantic version compare via injected installed version
	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-sem", Klass: ProvenanceGit,
		Row: map[string]any{
			"update_url": "https://example.com/TESTONLY-feed.yml",
			"revision":   sha,
		},
		HasClaimedURL: true, ClaimedUpdateURL: "https://example.com/TESTONLY-feed.yml",
	}, CheckProvenancedOpts{
		Fetch: func(string) (string, error) {
			return "version: \"2.0.0\"\nmin_hermes: \">=0.20\"\n", nil
		},
		HasInstalledVersion: true,
		InstalledVersion:    "1.5.0",
	})
	if r.Current != "1.5.0" || r.Latest != "2.0.0" || r.MinHermes != ">=0.20" {
		t.Fatalf("%+v", r)
	}
	if r.UpdateAvailable == nil || !*r.UpdateAvailable {
		t.Fatalf("%+v", r)
	}

	// missing installed version
	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-nover", Klass: ProvenanceGit,
		Row: map[string]any{"update_url": "https://example.com/TESTONLY-feed.yml", "revision": sha},
		HasClaimedURL: true, ClaimedUpdateURL: "https://example.com/TESTONLY-feed.yml",
	}, CheckProvenancedOpts{
		Fetch: func(string) (string, error) { return "version: \"2.0.0\"\n", nil },
	})
	if !strings.Contains(r.Reason, "records no version to compare") || !strings.Contains(r.Reason, "'2.0.0'") {
		t.Fatalf("%q", r.Reason)
	}

	// fetch error
	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-ferr", Klass: ProvenanceGit,
		Row: map[string]any{"update_url": "https://example.com/TESTONLY-feed.yml", "revision": sha},
		HasClaimedURL: true, ClaimedUpdateURL: "https://example.com/TESTONLY-feed.yml",
	}, CheckProvenancedOpts{
		Fetch: func(string) (string, error) { return "", errors.New("TESTONLY boom") },
	})
	if r.Reason != "feed fetch failed: TESTONLY boom" {
		t.Fatalf("%q", r.Reason)
	}

	// bad feed
	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-bad", Klass: ProvenanceGit,
		Row: map[string]any{"update_url": "https://example.com/TESTONLY-feed.yml", "revision": sha},
		HasClaimedURL: true, ClaimedUpdateURL: "https://example.com/TESTONLY-feed.yml",
	}, CheckProvenancedOpts{
		Fetch: func(string) (string, error) { return "[]", nil },
	})
	if !strings.HasPrefix(r.Reason, "feed unparseable:") {
		t.Fatalf("%q", r.Reason)
	}
}

func TestCheckProvenancedInjectedLSRemote(t *testing.T) {
	r := CheckProvenanced(LocalProvenance{
		Name: "testonly-ls", Klass: ProvenanceGit,
		Row: map[string]any{
			"source":   "https://github.com/TESTONLY/plugin.git",
			"revision": "oldrev",
		},
	}, CheckProvenancedOpts{
		LSRemote: func(src string) (string, error) {
			if src != "https://github.com/TESTONLY/plugin.git" {
				t.Fatalf("%s", src)
			}
			return "newrev", nil
		},
	})
	if r.Latest != "newrev" || r.UpdateAvailable == nil || !*r.UpdateAvailable {
		t.Fatalf("%+v", r)
	}

	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-nosrc", Klass: ProvenanceGit,
		Row: map[string]any{"revision": "x"},
	}, CheckProvenancedOpts{})
	if r.Reason != "no recorded source" {
		t.Fatalf("%q", r.Reason)
	}

	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-lserr", Klass: ProvenanceGit,
		Row: map[string]any{"source": "https://github.com/TESTONLY/plugin.git", "revision": "x"},
	}, CheckProvenancedOpts{
		LSRemote: func(string) (string, error) { return "", errors.New("TESTONLY git missing") },
	})
	if r.Reason != "ls-remote failed: TESTONLY git missing" {
		t.Fatalf("%q", r.Reason)
	}
}

func TestCheckProvenancedCatalogInjected(t *testing.T) {
	r := CheckProvenanced(LocalProvenance{
		Name: "testonly-cat", Klass: ProvenanceGit,
		Row: map[string]any{
			"catalog_name": "TESTONLY-plugin",
			"revision":     "aaa",
		},
	}, CheckProvenancedOpts{})
	if r.Klass != "catalog" || r.Reason != "catalog entry is unavailable; installed pin retained" {
		t.Fatalf("%+v", r)
	}

	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-rm", Klass: ProvenanceGit,
		Row: map[string]any{"catalog": map[string]any{"name": "TESTONLY-gone"}, "revision": "aaa"},
	}, CheckProvenancedOpts{
		CatalogProbe: func(name, hint string, allow bool) CatalogProbeResult {
			return CatalogProbeResult{RemovedReason: "policy TESTONLY"}
		},
	})
	if r.Reason != "removed from catalog: policy TESTONLY" {
		t.Fatalf("%q", r.Reason)
	}

	r = CheckProvenanced(LocalProvenance{
		Name: "testonly-ok", Klass: ProvenanceGit,
		Row: map[string]any{"catalog_name": "TESTONLY-plugin", "revision": "aaa"},
	}, CheckProvenancedOpts{
		CatalogProbe: func(string, string, bool) CatalogProbeResult {
			return CatalogProbeResult{EntryFound: true, EntrySHA: "bbb", RequiresHermes: ">=0.22"}
		},
	})
	if r.Latest != "bbb" || r.MinHermes != ">=0.22" || r.UpdateAvailable == nil || !*r.UpdateAvailable {
		t.Fatalf("%+v", r)
	}
}

func TestFormatCheckUpdateTable(t *testing.T) {
	falseVal := false
	rows := []CheckUpdateRow{
		FormatCheckUpdateRow(CheckResult{
			Name: "testonly-a", Klass: ProvenanceManual, Reason: "no provenance; not auto-updatable",
		}, ""),
		FormatCheckUpdateRow(CheckResult{
			Name: "testonly-b", Klass: ProvenanceGit, Current: "abcdefghijklmnop",
			UpdateAvailable: &falseVal,
		}, ""),
	}
	out := FormatCheckUpdateTable(rows)
	if !strings.Contains(out, "Plugin updates") || !strings.Contains(out, "testonly-a") {
		t.Fatalf("%s", out)
	}
	if !strings.Contains(out, "abcdefghijkl") || !strings.Contains(out, "up to date") {
		t.Fatalf("%s", out)
	}
	if !strings.Contains(out, CheckUpdatesFooter()) {
		t.Fatal("footer")
	}
}
