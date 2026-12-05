package plugins

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCheckLocalProvenanceManualDriftSelfCloned(t *testing.T) {
	r := CheckLocalProvenance(LocalProvenance{Name: "testonly-man", Klass: ProvenanceManual})
	if r.Reason != "no provenance; not auto-updatable" || r.Klass != ProvenanceManual {
		t.Fatalf("%+v", r)
	}

	r = CheckLocalProvenance(LocalProvenance{
		Name:  "testonly-drift",
		Klass: ProvenanceDrift,
		Row:   map[string]any{"source": "https://github.com/TESTONLY/plugin.git"},
	})
	want := "provenance drift — sidecar records 'https://github.com/TESTONLY/plugin.git' but the dir has no .git; reinstall from the recorded source"
	if r.Reason != want {
		t.Fatalf("%q", r.Reason)
	}
	r = CheckLocalProvenance(LocalProvenance{Name: "d2", Klass: ProvenanceDrift, Row: nil})
	if !strings.Contains(r.Reason, "records None") {
		t.Fatalf("%q", r.Reason)
	}

	r = CheckLocalProvenance(LocalProvenance{
		Name: "testonly-self", Klass: ProvenanceSelfCloned, Linked: false,
	})
	if r.Reason != "self-cloned; run `hermes plugins adopt` first" {
		t.Fatalf("%q", r.Reason)
	}
	r = CheckLocalProvenance(LocalProvenance{
		Name: "testonly-link", Klass: ProvenanceSelfCloned, Linked: true, RealPath: "/tmp/TESTONLY-real",
	})
	if r.Reason != "linked to /tmp/TESTONLY-real; pull updates in that checkout" {
		t.Fatalf("%q", r.Reason)
	}
}

func TestCheckLocalProvenancePinnedAndTrusting(t *testing.T) {
	r := CheckLocalProvenance(LocalProvenance{
		Name:  "testonly-pin",
		Klass: ProvenanceGit,
		Row: map[string]any{
			"pinned":   true,
			"revision": "abcdef0123456789deadbeef",
		},
	})
	if r.UpdateAvailable == nil || *r.UpdateAvailable {
		t.Fatal("pinned must be not-updatable")
	}
	if r.Reason != "pinned @ abcdef012345" || r.Current != "abcdef0123456789deadbeef" {
		t.Fatalf("%+v", r)
	}
	r = CheckLocalProvenance(LocalProvenance{
		Name: "testonly-pin2", Klass: ProvenanceGit,
		Row: map[string]any{"pinned": true},
	})
	if r.Reason != "pinned @ sha" {
		t.Fatalf("%q", r.Reason)
	}

	r = CheckLocalProvenance(LocalProvenance{
		Name: "testonly-newurl", Klass: ProvenanceGit,
		Row:              map[string]any{"revision": "abc"},
		HasClaimedURL:    true,
		ClaimedUpdateURL: "https://example.com/TESTONLY-feed.yml",
	})
	want := "manifest declares update_url 'https://example.com/TESTONLY-feed.yml' but no url was saved at install; run `hermes plugins trust-update-url` after review"
	if r.NeedsTrusting != want {
		t.Fatalf("%q", r.NeedsTrusting)
	}

	r = CheckLocalProvenance(LocalProvenance{
		Name: "testonly-mis", Klass: ProvenanceGit,
		Row: map[string]any{
			"update_url": "https://a.example/feed.yml",
			"revision":   "abc",
		},
		HasClaimedURL:    true,
		ClaimedUpdateURL: "https://b.example/feed.yml",
	})
	want = UpdateURLMismatchReason("https://a.example/feed.yml", "https://b.example/feed.yml")
	if r.NeedsTrusting != want {
		t.Fatalf("%q", r.NeedsTrusting)
	}

	r = CheckLocalProvenance(LocalProvenance{
		Name: "testonly-gone", Klass: ProvenanceGit,
		Row: map[string]any{"update_url": "https://a.example/feed.yml"},
	})
	want = "update_url mismatch: saved 'https://a.example/feed.yml', manifest declares None; run `hermes plugins trust-update-url` after review"
	if r.NeedsTrusting != want {
		t.Fatalf("%q", r.NeedsTrusting)
	}

	// matching urls → clean local result (ready for remote check leftover)
	r = CheckLocalProvenance(LocalProvenance{
		Name: "testonly-ok", Klass: ProvenanceGit,
		Row: map[string]any{
			"update_url": "https://example.com/feed.yml",
			"revision":   "deadbeefcafebabe",
		},
		HasClaimedURL:    true,
		ClaimedUpdateURL: "https://example.com/feed.yml",
	})
	if r.NeedsTrusting != "" || r.Reason != "" || r.Current != "deadbeefcafebabe" {
		t.Fatalf("%+v", r)
	}
}

func TestCheckResultToJSONAndStatusTypography(t *testing.T) {
	falseVal := false
	r := CheckResult{
		Name: "testonly-x", Klass: ProvenanceManual,
		Reason: "no provenance; not auto-updatable",
	}
	b, err := json.Marshal(r.ToJSON())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["name"] != "testonly-x" || m["class"] != "manual" || m["update_available"] != nil {
		t.Fatalf("%v", m)
	}
	if m["current"] != nil || m["needs_trusting"] != nil {
		t.Fatalf("%v", m)
	}

	r.UpdateAvailable = &falseVal
	r.Current = "abcdef0123459999"
	if FormatCheckUpdateCurrent(r.Current) != "abcdef012345" {
		t.Fatalf("%q", FormatCheckUpdateCurrent(r.Current))
	}
	if FormatCheckUpdateCurrent("") != "-" {
		t.Fatal("dash")
	}

	r = CheckResult{NeedsTrusting: "fix me"}
	if got := FormatCheckUpdateStatus(r, ""); got != "needs fixing\nfix me" {
		t.Fatalf("%q", got)
	}
	trueVal := true
	r = CheckResult{UpdateAvailable: &trueVal}
	if got := FormatCheckUpdateStatus(r, ""); got != "update available" {
		t.Fatalf("%q", got)
	}
	held := "needs Hermes >=9.9.9; this is 0.23.6"
	if got := FormatCheckUpdateStatus(r, held); !strings.HasPrefix(got, "update available after updating Hermes\n") || !strings.Contains(got, held) {
		t.Fatalf("%q", got)
	}
	r = CheckResult{UpdateAvailable: &falseVal}
	if FormatCheckUpdateStatus(r, "") != "up to date" {
		t.Fatal("up to date")
	}
	r = CheckResult{Reason: "no provenance; not auto-updatable"}
	if FormatCheckUpdateStatus(r, "") != "unknown\nno provenance; not auto-updatable" {
		t.Fatalf("%q", FormatCheckUpdateStatus(r, ""))
	}
	if !strings.Contains(CheckUpdatesFooter(), "hermes plugins update") {
		t.Fatal(CheckUpdatesFooter())
	}
}

func TestClaimedUpdateURLFromManifest(t *testing.T) {
	v, ok := ClaimedUpdateURLFromManifest(map[string]any{"update_url": "  https://example.com/TESTONLY.yml  "})
	if !ok || v != "https://example.com/TESTONLY.yml" {
		t.Fatalf("%v %v", v, ok)
	}
	if _, ok := ClaimedUpdateURLFromManifest(map[string]any{"update_url": "   "}); ok {
		t.Fatal("blank")
	}
	if _, ok := ClaimedUpdateURLFromManifest(nil); ok {
		t.Fatal("nil")
	}
}
