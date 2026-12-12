package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/codingctx"
)

func TestVerifyDetectOnlyOracle(t *testing.T) {
	oneshotHome(t)
	b, err := os.ReadFile("../../testdata/golden/oracle/verify.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Files  map[string]string
		Output string
	}
	if err = json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		root := t.TempDir()
		for name, body := range tc.Files {
			path := filepath.Join(root, name)
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		code, out, e := run("verify", root, "--detect-only", "--json")
		if code != 0 || out != tc.Output || e != "" {
			t.Errorf("%v\nexit %d %q\n%s\nwant %s", tc.Files, code, e, out, tc.Output)
		}
	}
}

func TestVerifyCLI(t *testing.T) {
	oneshotHome(t)
	t.Setenv("HERMES_VERIFY_ON_STOP", "false")
	root := t.TempDir()
	code, out, e := run("verify", root, "--json")
	if code != 1 || e != "" || !strings.Contains(out, `"error": "no-recipe"`) || !strings.Contains(out, codingctx.Resolve(root)) {
		t.Fatalf("no recipe: %d %s %s", code, out, e)
	}
	code, out, e = run("verify", filepath.Join(root, "absent"))
	if code != 2 || !strings.Contains(e, "error: not a directory:") || out != "" {
		t.Fatalf("invalid root: %d %s %s", code, out, e)
	}
	if err := os.Mkdir(filepath.Join(root, ".hermes"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, ".hermes", "environment.json")
	if err := os.WriteFile(file, []byte(`{"name":"Fixture","build":"printf build","test":["printf error >&2; exit 4","touch should-not-run"],"start":"false"}`), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, e = run("verify", root, "--save", "--detect-only", "--port", "3456")
	if code != 0 || !strings.Contains(out, "Saved manifest:") || !strings.Contains(out, `"port": 3456`) || e != "" {
		t.Fatalf("save %d %q %q", code, out, e)
	}
	code, out, e = run("verify", root, "--phase", "build", "--json")
	if code != 0 || !strings.Contains(out, `"source": "manifest"`) || !strings.Contains(out, `"outputTail": "build"`) || e != "" {
		t.Fatalf("partial %d %q %q", code, out, e)
	}
	code, out, e = run("verify", root, "--phase", "test", "--phase", "build")
	if code != 1 || !strings.Contains(out, "build  PASS") || !strings.Contains(out, "test   FAIL") || !strings.Contains(out, "Result: FAILED") || !strings.HasSuffix(out, "\nerror\n") || e != "" {
		t.Fatalf("failed %d %q %q", code, out, e)
	}
	if _, err := os.Stat(filepath.Join(root, "should-not-run")); !os.IsNotExist(err) {
		t.Fatal("executed past failure")
	}
}
