package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMcpListTypography(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	code, so, se := run("mcp", "list")
	if code != 0 {
		t.Fatalf("empty exit %d stderr=%q", code, se)
	}
	want, err := os.ReadFile("../../testdata/golden/p7/mcp_list_empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	if so != string(want) {
		t.Fatalf("empty list typography\n got: %q\nwant: %q", so, string(want))
	}

	cfg := "" +
		"mcp_servers:\n" +
		"  echo:\n" +
		"    command: /usr/bin/true\n" +
		"    args: [\"--stdio\"]\n" +
		"    enabled: true\n" +
		"  docs:\n" +
		"    url: https://mcp.example.test/v1\n" +
		"    enabled: false\n" +
		"  picks:\n" +
		"    command: python\n" +
		"    tools:\n" +
		"      include: [a, b]\n" +
		"  minus:\n" +
		"    command: python\n" +
		"    tools:\n" +
		"      exclude: [x]\n" +
		"  legacy:\n" +
		"    command: python\n" +
		"    disabled: true\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	code, so, se = run("mcp", "list")
	if code != 0 {
		t.Fatalf("list exit %d stderr=%q", code, se)
	}
	want, err = os.ReadFile("../../testdata/golden/p7/mcp_list_servers.txt")
	if err != nil {
		t.Fatal(err)
	}
	if so != string(want) {
		t.Fatalf("server list typography\n got: %q\nwant: %q", so, string(want))
	}
	for _, needle := range []string{"sk-live", "xoxb-", "ghp_", "AKIA", "password="} {
		if strings.Contains(so, needle) || strings.Contains(se, needle) {
			t.Fatalf("list typography leaked a credential-shaped token (%s)", needle)
		}
	}
}

func TestMcpAddStaysNotImplemented(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	code, so, se := run("mcp", "add", "--help")
	if code != 0 {
		t.Fatalf("help should still work: exit %d stderr=%q stdout=%q", code, se, so)
	}
	code, _, se = run("mcp", "add", "x")
	if code != 70 || !strings.Contains(se, "not implemented yet") {
		t.Fatalf("mcp add must stay not-implemented on main: exit %d stderr=%q", code, se)
	}
}
