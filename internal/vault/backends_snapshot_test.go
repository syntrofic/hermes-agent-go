package vault

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoginSnapshotFreezesMetadataAndVaultSelector(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	profile := t.TempDir()
	exe, logPath := writeFakeManager(t, "op", `
printf '%s\n' "$*" >> "$(dirname "$0")/op.log"
case "$1 $2" in
  "item list")
    if [ ! -f "$(dirname "$0")/rebound" ]; then
      printf '%s\n' '[{"id":"item","title":"First","vault":{"id":"vault-first"},"additional_information":"jane@example.com","urls":[{"href":"https://first.example/login"}]}]'
    else
      printf '%s\n' '[{"id":"item","title":"Second","vault":{"id":"vault-second"},"additional_information":"other@example.com","urls":[{"href":"https://second.example/login"}]}]'
    fi;;
  "item get")
    case "$*" in *"--vault vault-first"*) printf 'TESTONLY-first-password\n';; *) exit 1;; esac;;
  *) exit 2;;
esac
`)
	if err := writeManagerBinary(t, profile, "onepassword", exe); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepathProfileEnv(profile), []byte("OP_SERVICE_ACCOUNT_TOKEN=TESTONLY-service-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	backend := NewLoginBackend(profile, "onepassword")
	snapshot, err := backend.Snapshot("op:item")
	if err != nil {
		t.Fatal(err)
	}
	meta := snapshot.Meta()
	if meta["origin"] != "https://first.example" || meta["identifier"] != "jane@example.com" {
		t.Fatalf("snapshot metadata = %#v", meta)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(exe), "rebound"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	secret, err := snapshot.ResolveSecret()
	if err != nil || secret["password"] != "TESTONLY-first-password" {
		t.Fatalf("snapshot secret = %#v, %v", secret, err)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(log), "item list") != 1 || !strings.Contains(string(log), "item get item --vault vault-first --fields label=password --reveal") {
		t.Fatalf("snapshot re-listed or changed selector: %s", log)
	}
}

func TestLoginSnapshotOTPUsesFrozenSelector(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	profile := t.TempDir()
	exe, logPath := writeFakeManager(t, "op", `
printf '%s\n' "$*" >> "$(dirname "$0")/op.log"
case "$1 $2" in
  "item list") printf '%s\n' '[{"id":"item","title":"Example","vault":{"id":"vault-a"},"additional_information":"jane@example.com","urls":[{"href":"https://example.com/login"}]}]';;
  "item get")
    case "$*" in *"--vault vault-a"*) ;; *) exit 1;; esac
    case "$*" in *"--otp"*) printf '123456\n';; *) exit 1;; esac;;
  *) exit 2;;
esac
`)
	if err := writeManagerBinary(t, profile, "onepassword", exe); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepathProfileEnv(profile), []byte("OP_SERVICE_ACCOUNT_TOKEN=TESTONLY-service-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := NewLoginBackend(profile, "onepassword").Snapshot("op:item")
	if err != nil {
		t.Fatal(err)
	}
	code, err := snapshot.ResolveOTP()
	if err != nil || code != "123456" {
		t.Fatalf("snapshot OTP = %q, %v", code, err)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(log), "item list") != 1 || !strings.Contains(string(log), "item get item --vault vault-a --otp") {
		t.Fatalf("OTP re-listed or changed selector: %s", log)
	}
}

func filepathProfileEnv(profile string) string {
	return filepath.Join(ProfileHome(profile), ".env")
}
