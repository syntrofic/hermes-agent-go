package cli

import (
	"os"
	"testing"
)

func TestSetupLoginLogoutDoctorMatchOfficial(t *testing.T) {
	isolateAuthTestEnvironment(t)
	t.Setenv("HERMES_MANAGED", "")
	t.Setenv("HERMES_SHARED_AUTH_DIR", t.TempDir())
	replayOracleHomeSuite(t, "setup_login_doctor.json")
}

func TestModelNonTTYOfficial(t *testing.T) {
	oneshotHome(t)
	want, err := os.ReadFile("testdata/oracle/acp_setup/setup-nontty.stderr")
	if err != nil {
		t.Fatal(err)
	}
	code, out, stderr := runWithStdin("", "model")
	if code != 1 || out != "" || stderr != string(want) {
		t.Fatalf("model exit %d stdout=%q stderr=%q", code, out, stderr)
	}
}
