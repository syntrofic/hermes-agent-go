package cli

import (
	"strings"
	"testing"
)

func TestPluginsDoctorCIStatus(t *testing.T) {
	oneshotHome(t)
	for _, ci := range []bool{false, true} {
		args := []string{"plugins", "doctor", "testonly-x"}
		want := 0
		if ci {
			args = append(args, "--ci")
			want = 1
		}
		code, so, se := run(args...)
		if code != want || !strings.Contains(so, "ERROR:") || !strings.Contains(so, "testonly-x") || se != "" {
			t.Errorf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
		}
	}
}
