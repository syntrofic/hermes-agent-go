package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These stock CLI recordings use only synthetic pool rows in throwaway
// profile homes. They compare stdout, stderr, exit, and masked auth.json.
func TestAuthPoolMatchOfficial(t *testing.T) {
	isolateAuthTestEnvironment(t)
	replayOracleHomeSuite(t, "auth_pool.json")
	replayOracleHomeSuite(t, "auth_status_local.json")
}

func TestAuthPoolDoesNotEchoCredentials(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HERMES_HOME", h)
	t.Setenv("HOME", h)
	t.Setenv("NO_COLOR", "1")
	const secret = "TESTONLY_never_echo_value"
	raw := `{"providers":{},"credential_pool":{"demo":[{"id":"local","source":"manual","access_token":"` + secret + `","refresh_token":"` + secret + `","last_error_message":"` + secret + `","label":"sensitive ` + secret + `","auth_type":"api_key","priority":0}]}}`
	if err := os.WriteFile(filepath.Join(h, "auth.json"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"auth", "list", "demo"}, {"auth", "status", "demo"}, {"auth", "reset", "demo", "local"}, {"auth", "priority", "demo", "local", "0"}, {"auth", "remove", "demo", "local"}} {
		code, out, errors := run(args...)
		if code != 0 {
			t.Fatalf("%s returned %d", args[1], code)
		}
		if strings.Contains(out+errors, secret) {
			t.Fatalf("%s exposed credential content", args[1])
		}
	}
}

func TestAuthPoolAmbiguousTargetIsReadOnly(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HERMES_HOME", h)
	t.Setenv("HOME", h)
	raw := `{"providers":{},"credential_pool":{"demo":[{"id":"a","label":"same","priority":0},{"id":"b","label":"SAME","priority":1}]}}`
	path := filepath.Join(h, "auth.json")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if code, _, err := run("auth", "remove", "demo", "same"); code != 1 || !strings.Contains(err, "Ambiguous credential label") {
		t.Fatal("ambiguous credential removal was not refused")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != raw {
		t.Fatal("refused removal modified auth.json")
	}
}
