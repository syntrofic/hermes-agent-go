package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func TestApprovalsSudoStdinAndScanIncomplete(t *testing.T) {
	tmp := t.TempDir()
	hh := filepath.Join(tmp, ".hermes")
	if err := os.MkdirAll(hh, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", tmp)
	t.Setenv("HERMES_HOME", hh)

	write := func(body string) {
		if err := os.WriteFile(filepath.Join(hh, "config.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// sudo -S → hardline-deny via stdin guard
	write("model:\n  default: TESTONLY\n")
	var out, errB bytes.Buffer
	code := Run([]string{"approvals", "test", "--", "sudo", "-S", "id"}, &out, &errB)
	if code != exitDeny || !strings.Contains(out.String(), tools.SudoStdinDescription) {
		t.Fatalf("sudo -S: exit=%d out=%s", code, out.String())
	}

	pad := strings.Repeat(`v=$(grep -o "[^\"]*" f)`+"\n", 500)
	if !tools.HardlineScanIncomplete(pad) {
		t.Fatal("expected incomplete pad")
	}

	// mode off (YAML bool false) + incomplete → scan-incomplete-deny
	write("model:\n  default: TESTONLY\napprovals:\n  mode: off\n")
	out.Reset()
	errB.Reset()
	code = Run([]string{"approvals", "test", "--", pad}, &out, &errB)
	if code != exitDeny || !strings.Contains(out.String(), "scan-incomplete-deny") {
		t.Fatalf("mode off incomplete: exit=%d out=%s", code, out.String()[:min(400, out.Len())])
	}

	// manual + incomplete → ask-approval
	write("model:\n  default: TESTONLY\n")
	out.Reset()
	errB.Reset()
	code = Run([]string{"approvals", "test", "--", pad}, &out, &errB)
	if code != exitAsk || !strings.Contains(out.String(), "ask-approval") {
		t.Fatalf("manual incomplete: exit=%d out=%s", code, out.String()[:min(400, out.Len())])
	}
}

func TestDeriveAllowlistGlob(t *testing.T) {
	if g := deriveAllowlistGlob("git push --force origin main"); g != "git push *" {
		t.Fatalf("got %q", g)
	}
	if g := deriveAllowlistGlob("docker restart web"); g != "docker restart *" {
		t.Fatalf("got %q", g)
	}
	if g := deriveAllowlistGlob("rm -rf /tmp/x"); g != "" { // unsafe root
		t.Fatalf("unsafe root glob %q", g)
	}
}
