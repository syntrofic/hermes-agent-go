package approvals

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGrantLifecycleAndPermanentRevocation(t *testing.T) {
	profile := t.TempDir()
	if Bypass(profile) {
		t.Fatal("empty profile bypassed approvals")
	}
	if Approved(profile, "one", "cua:click:background") {
		t.Fatal("missing grant approved")
	}
	if err := Record(profile, "one", "cua:click:background", "session"); err != nil {
		t.Fatal(err)
	}
	if !Approved(profile, "one", "cua:click:background") || Approved(profile, "two", "cua:click:background") {
		t.Fatal("session grant leaked or missing")
	}
	Release(profile, "one")
	if Approved(profile, "one", "cua:click:background") {
		t.Fatal("session grant survived release")
	}
	if err := Record(profile, "one", "cua:click:background", "always"); err != nil {
		t.Fatal(err)
	}
	if !Approved(profile, "two", "cua:click:background") {
		t.Fatal("permanent grant missing")
	}
	path := filepath.Join(profile, "config.yaml")
	if err := os.WriteFile(path, []byte("command_allowlist: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if Approved(profile, "two", "cua:click:background") {
		t.Fatal("revoked permanent grant still approved")
	}
}

func TestBypassAndMalformedAllowlist(t *testing.T) {
	profile := t.TempDir()
	path := filepath.Join(profile, "config.yaml")
	if err := os.WriteFile(path, []byte("approvals:\n  mode: 'off'\ncommand_allowlist: wrong\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if !Bypass(profile) {
		t.Fatal("off mode ignored")
	}
	if Approved(profile, "one", "cua:click:background") {
		t.Fatal("malformed allowlist approved")
	}
	if err := Record(profile, "one", "cua:click:background", "always"); err != nil {
		t.Fatal(err)
	}
	if !Approved(profile, "two", "cua:click:background") {
		t.Fatal("valid grant not added to malformed list")
	}
}
