package cli

import (
	"strings"
	"testing"
)

func TestOneshotOfficialOpenAIMissingKeyTypography(t *testing.T) {
	p9aHome(t)
	code, so, se := run("--provider", "openai", "-m", "gpt-4o", "-z", "hi")
	if code != 1 || so != "" {
		t.Fatalf("exit %d stdout=%q stderr=%q", code, so, se)
	}
	if !strings.Contains(se, "No usable credentials found for provider 'openai'. Set OPENAI_API_KEY.") {
		t.Fatalf("stderr %q", se)
	}
}

func TestOneshotOpenAICodexRequiresLogin(t *testing.T) {
	p9aHome(t)
	code, so, se := run("--provider", "openai-codex", "-m", "gpt-5", "-z", "hi")
	if code != 70 || !strings.Contains(se, "Hermes is not logged into openai-codex.") {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	if so != "" {
		t.Fatalf("stdout %q", so)
	}
}
