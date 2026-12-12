package cli

import "testing"

func TestLspMatchOfficial(t *testing.T) {
	replayOracleHomeSuiteWithSetup(t, "lsp.json", func(t *testing.T, tc *oracleHomeCase) {
		// The recording has no language servers on PATH. Xcode provides clangd in /usr/bin.
		empty := t.TempDir()
		for i := range tc.Steps {
			tc.Steps[i].Env["PATH"] = empty
		}
	})
}
