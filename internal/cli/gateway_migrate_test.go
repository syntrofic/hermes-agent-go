package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
)

func TestGatewayMigrationMatchOfficial(t *testing.T) {
	raw, err := os.ReadFile("../gateway/testdata/migrate_plan.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Dry, Multi, Flag bool
		Stdout           string
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil || len(fixtures) != 4 {
		t.Fatal("bad upstream fixtures")
	}
	for _, fixture := range fixtures {
		root, calls := isolateGatewayManager(t, "darwin")
		if fixture.Multi {
			dir := filepath.Join(root, "profiles", "work")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("{}\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if fixture.Flag {
			if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte("gateway:\n  multiplex_profiles: true\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		args := []string{"gateway", "migrate"}
		if fixture.Dry {
			args = append(args, "--dry-run")
		}
		code, out, e := run(args...)
		want := strings.ReplaceAll(fixture.Stdout, "<ROOT>", root)
		if code != 0 || out != want || e != "" || len(*calls) != 0 {
			t.Fatalf("migration output %d %q, expected %q", code, out, want)
		}
	}
}

func TestGatewayMigratePreflight(t *testing.T) {
	root, calls := isolateGatewayManager(t, "linux")
	child := filepath.Join(root, "profiles", "work")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, child} {
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("TELEGRAM_BOT_TOKEN=TESTONLY_duplicate\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, flag := range []string{"--dry-run", "--yes"} {
		code, out, e := run("gateway", "migrate", flag)
		if (code == 0) != (flag == "--dry-run") || strings.Contains(out+e, "TESTONLY") || !strings.Contains(out, "TELEGRAM_BOT_TOKEN") || len(*calls) > 0 {
			t.Fatalf("bad preflight %d", code)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "gateway_migration.json")); !os.IsNotExist(err) {
		t.Fatal("preflight wrote a manifest")
	}
}

func TestGatewayMigrateLegacyOffline(t *testing.T) {
	dir, calls := isolateGatewayManager(t, "linux")
	prev := gatewayManager
	gatewayManager = func(system bool) *gateway.Supervisor {
		s := prev(system)
		if system {
			s.UnitDir = filepath.Join(dir, "system")
		}
		return s
	}
	t.Cleanup(func() { gatewayManager = prev })
	user := gatewayManager(false)
	if err := os.MkdirAll(user.UnitDir, 0700); err != nil {
		t.Fatal(err)
	}
	unit := user.LegacyPath()
	if err := os.WriteFile(unit, []byte("# ExecStart=/bin/hermes gateway run\nExecStart=/usr/bin/other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if rc, out, _ := run("gateway", "migrate-legacy", "--yes"); rc != 0 || !strings.Contains(out, "No legacy") || len(*calls) != 0 {
		t.Fatal("touched unrelated service")
	}
	if err := os.WriteFile(unit, []byte("[Service]\nExecStart=/bin/hermes gateway run\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if rc, out, _ := run("gateway", "migrate-legacy", "--dry-run"); rc != 0 || !strings.Contains(out, "nothing removed") || len(*calls) != 0 {
		t.Fatal("dry run modified service")
	}
	if rc, _, _ := runWithStdin("n\n", "gateway", "migrate-legacy"); rc != 0 || len(*calls) != 0 {
		t.Fatal("ignored decline")
	}
	if rc, _, _ := run("gateway", "migrate-legacy", "--yes"); rc != 0 || strings.Join(*calls, ",") != "systemctl --user stop hermes.service,systemctl --user disable hermes.service,systemctl --user daemon-reload" {
		t.Fatal("missing legacy service sequence")
	}
	if _, err := os.Lstat(unit); !os.IsNotExist(err) {
		t.Fatal("legacy unit still present")
	}
}

func TestGatewayBackendReportOffline(t *testing.T) {
	root, calls := isolateGatewayManager(t, "darwin")
	prev := migrationBackendPIDs
	migrationBackendPIDs = func() []int { return nil }
	t.Cleanup(func() { migrationBackendPIDs = prev })
	if code, out, e := run("gateway", "migrate", "--backends", "--json"); code != 0 || e != "" || !strings.Contains(out, `"backends": []`) {
		t.Fatalf("unexpected report %d %q", code, out)
	}
	path := filepath.Join(root, "backend_migration.json")
	if err := os.WriteFile(path, []byte(`{"state":"done","step":"verify","secret":"TESTONLY_ignore","steps":[{"name":"verify","state":"done","token":"TESTONLY_ignore"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range [][]string{nil, {"--json"}} {
		code, out, e := run(append([]string{"gateway", "migrate", "--backends", "--status"}, format...)...)
		if code != 0 || !strings.Contains(out, "verify") || strings.Contains(out+e, "TESTONLY") || len(*calls) != 0 {
			t.Fatal("backend report leaked secrets or mutated services")
		}
	}
}
