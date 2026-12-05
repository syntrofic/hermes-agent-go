package plugins

import (
	"strings"
	"testing"
)

func TestRequiresAuthNoticeCombinesProvidersAndOAuth(t *testing.T) {
	man := map[string]any{
		"requires_auth": []any{"openai"},
		"oauth": []any{map[string]any{
			"id":              "testonly-oauth",
			"authorize_url":   "https://auth.example/authorize",
			"token_url":       "https://auth.example/token",
			"scopes":          []any{"read"},
			"client_id_env":   "TESTONLY_CLIENT_ID",
			"hosts":           []any{"api.example"},
		}},
	}
	got := RequiresAuthNotice(man)
	want := "Uses your sign-in for: openai (Hermes sends the requests; the plugin never receives the token); " +
		"Signs in to testonly-oauth at auth.example for api.example with `hermes auth add <plugin>:testonly-oauth` " +
		"(Hermes stores and refreshes the token; the plugin never receives it)"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	line := FormatSignInFromManifest(man)
	if !strings.HasPrefix(line, "Sign-in: ") || !strings.Contains(line, "hermes auth add") {
		t.Fatalf("%q", line)
	}
	if FormatSignInFromManifest(nil) != "" {
		t.Fatal("empty")
	}
	authOnly := RequiresAuthNotice(map[string]any{"requires_auth": []any{"openai"}})
	if strings.Contains(authOnly, "hermes auth") {
		t.Fatalf("oauth leaked into auth-only: %q", authOnly)
	}
}

func TestHTTPSUpdateURL(t *testing.T) {
	ok, err := HTTPSUpdateURL("https://example.com/feed.yml")
	if err != nil || ok != "https://example.com/feed.yml" {
		t.Fatalf("%q %v", ok, err)
	}
	_, err = HTTPSUpdateURL("http://evil.example/feed.yml")
	if err == nil || !strings.Contains(err.Error(), "update_url must be an https:// URL, got 'http://evil.example/feed.yml'") {
		t.Fatalf("%v", err)
	}
	_, err = HTTPSUpdateURL("file:///tmp/TESTONLY-feed")
	if err == nil {
		t.Fatal("expected refuse")
	}
}

func TestParseFeedYML(t *testing.T) {
	feed, err := ParseFeedYML(`
version: "1.2.3"
min_hermes: ">=0.20"
notes_url: https://example.com/notes
artifacts:
  git: https://github.com/TESTONLY/plugin.git
  bundle: https://example.com/b.tgz
`)
	if err != nil {
		t.Fatal(err)
	}
	if feed["version"] != "1.2.3" || feed["min_hermes"] != ">=0.20" {
		t.Fatalf("%v", feed)
	}
	arts := feed["artifacts"].(map[string]any)
	if arts["git"] != "https://github.com/TESTONLY/plugin.git" {
		t.Fatalf("%v", arts)
	}
	if _, err := ParseFeedYML("[]"); err == nil || err.Error() != "feed must be a YAML mapping" {
		t.Fatalf("%v", err)
	}
	if _, err := ParseFeedYML("name: only\n"); err == nil || err.Error() != "feed missing 'version'" {
		t.Fatalf("%v", err)
	}
	if _, err := ParseFeedYML("version: x\nartifacts:\n  git: 1\n"); err == nil || err.Error() != "feed artifacts.git must be a string" {
		t.Fatalf("%v", err)
	}
}

func TestSelfClonedNextStepAndMismatch(t *testing.T) {
	if got := SelfClonedNextStep("/tmp/TESTONLY-real", true); got != "linked to /tmp/TESTONLY-real; pull updates in that checkout" {
		t.Fatalf("%q", got)
	}
	if got := SelfClonedNextStep("", false); got != "self-cloned; run `hermes plugins adopt` first" {
		t.Fatalf("%q", got)
	}
	got := UpdateURLMismatchReason("https://a.example/feed.yml", "https://b.example/feed.yml")
	want := "update_url mismatch: saved 'https://a.example/feed.yml', manifest declares 'https://b.example/feed.yml'; run `hermes plugins trust-update-url` after review"
	if got != want {
		t.Fatalf("%q", got)
	}
}

func TestHeldForNewerHermesAndVersionIsNewer(t *testing.T) {
	if got := HeldForNewerHermes(">=9.9.9", "0.23.6"); got != "needs Hermes >=9.9.9; this is 0.23.6" {
		t.Fatalf("%q", got)
	}
	if HeldForNewerHermes(">=0.20", "0.23.6") != "" {
		t.Fatal("should pass")
	}
	if HeldForNewerHermes("", "0.23.6") != "" {
		t.Fatal("empty")
	}
	newer, known := VersionIsNewer("2.0.0", "1.9.9")
	if !known || !newer {
		t.Fatalf("%v %v", newer, known)
	}
	newer, known = VersionIsNewer("1.0", "1.0")
	if !known || newer {
		t.Fatalf("%v %v", newer, known)
	}
	newer, known = VersionIsNewer("not-a-ver", "1.0")
	if known || newer {
		t.Fatalf("%v %v", newer, known)
	}
}
