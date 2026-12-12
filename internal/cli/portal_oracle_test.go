package cli

import (
	"os/exec"
	"testing"
)

func TestPortalMatchOfficial(t *testing.T) {
	ok, err := exec.LookPath("true")
	if err != nil {
		t.Fatal(err)
	}
	replayOracleHomeSuiteWithSetup(t, "portal.json", func(t *testing.T, tc *oracleHomeCase) {
		for _, step := range tc.Steps {
			if step.Env["BROWSER"] == "/bin/true" {
				step.Env["BROWSER"] = ok
			}
		}
	})
}
