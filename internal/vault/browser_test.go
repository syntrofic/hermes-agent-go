package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
)

func TestTOTPRFC6238LeadingZeroSHA256SHA512(t *testing.T) {
	for _, tc := range []struct {
		seed string
		at   time.Time
		want string
	}{
		{"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", time.Unix(59, 0), "287082"},
		{"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ|8|30|SHA1", time.Unix(59, 0), "94287082"},
		{"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ|8|30|SHA256", time.Unix(59, 0), "32247374"},
		{"AAAQEAYEAUDAOCAJBIFQYDIOB4IBCEQTCQKRMFYYDENBWHA5DYPSAIJCEMSCKJRHFAUSUKZMFUXC6MBRGIZTINJWG44DSOR3HQ6T4PY|8|30|SHA512", time.Unix(59, 0), "94267899"},
		{"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ|6|30|SHA1", time.Unix(1111111109, 0), "081804"},
	} {
		got, err := TOTPNow(tc.seed, tc.at)
		if err != nil || got != tc.want {
			t.Fatalf("TOTPNow(%q, %d) = %q, %v; want %q", tc.seed, tc.at.Unix(), got, err, tc.want)
		}
	}
}

func TestNormalizeOriginBrowserSerializer(t *testing.T) {
	for input, want := range map[string]string{
		"HTTPS://Example.COM:443/login":        "https://example.com",
		"http://example.com:80/path":           "http://example.com",
		"http://[::1]:80/a":                    "http://[::1]",
		"http://[::ffff:127.0.0.1]:8080/":      "http://[::ffff:7f00:1]:8080",
		"http://[2001:0DB8:0:0:0:0:0:1]:8080/": "http://[2001:db8::1]:8080",
	} {
		got, err := NormalizeOrigin(input)
		if err != nil || got != want {
			t.Fatalf("NormalizeOrigin(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
}

func TestManagerOriginsExcludeNeverAndNonWeb(t *testing.T) {
	got := managerOrigins([]any{
		map[string]any{"uri": "https://amazon.co.uk/signin", "match": 0},
		map[string]any{"uri": "https://www.amazon.co.uk", "match": 1},
		map[string]any{"uri": "https://eu.account.amazon.com", "match": 2},
		map[string]any{"uri": "androidapp://com.amazon.shopping", "match": 3},
		map[string]any{"uri": "not a url", "match": 0},
		map[string]any{"uri": "https://never.amazon.co.uk", "match": 5},
	}, "bitwarden")
	want := []string{"https://amazon.co.uk", "https://www.amazon.co.uk", "https://eu.account.amazon.com"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("origins = %#v; want %#v", got, want)
	}
	if got := managerOrigins([]any{map[string]any{"href": "androidapp://com.example"}}, "onepassword"); len(got) != 1 || got[0] != "androidapp://com.example" {
		t.Fatalf("app-only origin = %#v", got)
	}
}

func TestUnlockProfileIsolationAndLockRace(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	first, second := t.TempDir(), t.TempDir()
	generation := BeginUnlock(first, "bitwarden")
	if !StoreSessionToken(first, "bitwarden", "TESTONLY-first", "session-a", generation) {
		t.Fatal("first token rejected")
	}
	if SessionToken(second, "bitwarden") != "" {
		t.Fatal("token crossed profiles")
	}
	other := BeginUnlock(second, "bitwarden")
	if !StoreSessionToken(second, "bitwarden", "TESTONLY-second", "session-b", other) {
		t.Fatal("second token rejected")
	}
	ReleaseProfileSession(first, "session-b")
	if SessionToken(first, "bitwarden") != "TESTONLY-first" {
		t.Fatal("sibling teardown removed another session's token")
	}
	LockProfile(first, "")
	if SessionToken(first, "bitwarden") != "" || SessionToken(second, "bitwarden") != "TESTONLY-second" {
		t.Fatal("profile lock crossed a profile boundary")
	}
	late := BeginUnlock(first, "onepassword")
	LockProfile(first, "")
	if StoreSessionToken(first, "onepassword", "TESTONLY-late", "session-a", late) {
		t.Fatal("late unlock undan an all-manager lock")
	}
	process := BeginUnlock(first, "bitwarden")
	LockEveryProfile()
	if StoreSessionToken(first, "bitwarden", "TESTONLY-late-process", "session-a", process) {
		t.Fatal("late unlock undan process shutdown")
	}
}

func TestUnlockSessionTeardownFencesExpiredLateUnlock(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	profile := t.TempDir()
	restore := SetUnlockIdleTTLForTest(20 * time.Millisecond)
	defer restore()
	generation := BeginUnlock(profile, "bitwarden")
	if !StoreSessionToken(profile, "bitwarden", "TESTONLY-old", "session-a", generation) {
		t.Fatal("token rejected")
	}
	late := BeginUnlock(profile, "bitwarden")
	time.Sleep(50 * time.Millisecond)
	ReleaseProfileSession(profile, "session-a")
	if StoreSessionToken(profile, "bitwarden", "TESTONLY-late", "session-a", late) {
		t.Fatal("late unlock restored an expired session's token")
	}
}

func TestUnlockIdleTTLDropsBytes(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	profile := t.TempDir()
	restore := SetUnlockIdleTTLForTest(20 * time.Millisecond)
	defer restore()
	generation := BeginUnlock(profile, "bitwarden")
	StoreSessionToken(profile, "bitwarden", "TESTONLY-idle", "", generation)
	time.Sleep(50 * time.Millisecond)
	if IsProfileUnlocked(profile, "bitwarden") || SessionToken(profile, "bitwarden") != "" {
		t.Fatal("idle token survived its TTL")
	}
}

func writeFakeManager(t *testing.T, name, script string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, name)
	logPath := filepath.Join(dir, name+".log")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return exe, logPath
}

func TestBitwardenUnlockUsesChildPasswordEnvAndOnlyManagerToken(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	profile := t.TempDir()
	exe, logPath := writeFakeManager(t, "bw", `
printf '%s\n' "$*" >> "$(dirname "$0")/bw.log"
if [ "$1" = unlock ]; then
  [ "$HERMES_BW_MASTER" = "TESTONLY master" ] || exit 1
  [ -z "$BW_SESSION" ] || exit 1
  printf 'TESTONLY-session\n'
  exit 0
fi
[ "$BW_SESSION" = TESTONLY-session ] || exit 1
case "$1 $2" in
  "list items") printf '[]\n';;
  "get password") printf 'TESTONLY-password\n';;
  "get totp") printf '123456\n';;
  *) exit 2;;
esac
`)
	if err := SetSourceEnabledFor(profile, "bitwarden", true); err != nil {
		t.Fatal(err)
	}
	if err := writeManagerBinary(t, profile, "bitwarden", exe); err != nil {
		t.Fatal(err)
	}
	backend := NewLoginBackend(profile, "bitwarden")
	if err := backend.Unlock("TESTONLY master"); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.ListItems(); err != nil {
		t.Fatal(err)
	}
	if secret, err := backend.ResolveSecret("bw:item"); err != nil || secret["password"] != "TESTONLY-password" {
		t.Fatalf("secret = %#v, %v", secret, err)
	}
	if code, err := backend.ResolveOTP("bw:item"); err != nil || code != "123456" {
		t.Fatalf("otp = %q, %v", code, err)
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(logData)
	if !strings.Contains(log, "unlock --raw --nointeraction --passwordenv HERMES_BW_MASTER") || strings.Contains(log, "TESTONLY master") {
		t.Fatalf("master password contract: %s", log)
	}
	if os.Getenv("HERMES_BW_MASTER") != "" || os.Getenv("BW_SESSION") != "" {
		t.Fatal("manager credentials entered the parent environment")
	}
}

func TestOnePasswordServiceAccountNamesVault(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	profile := t.TempDir()
	exe, logPath := writeFakeManager(t, "op", `
printf '%s\n' "$*" >> "$(dirname "$0")/op.log"
case "$1 $2" in
  "item list") printf '%s\n' '[{"id":"item-b","title":"Example","vault":{"id":"vault-b"},"additional_information":"jane@example.com","urls":[{"href":"https://example.com/login"}]}]';;
  "item get")
    case "$*" in *"--vault vault-b"*) ;; *) exit 1;; esac
    case "$*" in *"--otp"*) printf '654321\n';; *) printf 'TESTONLY-password\n';; esac;;
  *) exit 2;;
esac
`)
	if err := writeManagerBinary(t, profile, "onepassword", exe); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ProfileHome(profile), ".env"), []byte("OP_SERVICE_ACCOUNT_TOKEN=TESTONLY-service-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	backend := NewLoginBackend(profile, "onepassword")
	if !backend.IsUnlocked() {
		t.Fatal("service account did not satisfy unlock state")
	}
	if secret, err := backend.ResolveSecret("op:item-b"); err != nil || secret["password"] != "TESTONLY-password" {
		t.Fatalf("secret = %#v, %v", secret, err)
	}
	if code, err := backend.ResolveOTP("op:item-a"); err != nil || code != "" {
		t.Fatalf("missing item OTP = %q, %v", code, err)
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(logData), "item list") != 2 || !strings.Contains(string(logData), "item get item-b --vault vault-b") {
		t.Fatalf("vault selection contract: %s", logData)
	}
}

func writeManagerBinary(t *testing.T, profile, name, path string) error {
	t.Helper()
	t.Setenv("PATH", filepath.Dir(path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	err := config.WriteConfigKeys(filepath.Join(ProfileHome(profile), "config.yaml"), config.KV{
		Key: "vault." + name + ".binary_path", Value: path,
	})
	if err != nil {
		return err
	}
	dir := filepath.Join(profile, "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	link := filepath.Join(dir, name)
	if err := os.Symlink(path, link); err != nil && !os.IsExist(err) {
		return err
	}
	return nil
}

func TestManagerListMetadataNeverContainsPassword(t *testing.T) {
	profile := t.TempDir()
	exe, _ := writeFakeManager(t, "bw", `
case "$1 $2" in
  "list items")
    printf '%s\n' '[{"id":"item","type":1,"name":"Example","creationDate":"2026-01-01T00:00:00Z","password":"TESTONLY-never-list","login":{"username":"jane@example.com","password":"TESTONLY-never-list","uris":[{"uri":"https://example.com"}]}}]';;
  "get password") printf 'TESTONLY-never-list\n';;
  *) exit 2;;
esac
`)
	if err := writeManagerBinary(t, profile, "bitwarden", exe); err != nil {
		t.Fatal(err)
	}
	backend := NewLoginBackend(profile, "bitwarden")
	if !StoreSessionToken(profile, "bitwarden", "TESTONLY-list-token", "", BeginUnlock(profile, "bitwarden")) {
		t.Fatal("list token rejected")
	}
	items, err := backend.ListItems()
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %#v, %v", items, err)
	}
	raw, _ := json.Marshal(items)
	if strings.Contains(string(raw), "TESTONLY-never-list") || items[0]["id"] != "bw:item" {
		t.Fatalf("metadata leaked or malformed: %s", raw)
	}
}
