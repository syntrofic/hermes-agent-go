package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func TestOneshotLiveSkillsIndex(t *testing.T) {
	home := oneshotHome(t)
	skillDir := filepath.Join(home, "skills", "general", "fixture-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: fixture-skill\ndescription: A live-scan typography fixture\n---\n# fixture-skill\nNot a real capability.\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	var captured []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OPENAI_BASE_URL", srv.URL)

	code, so, se := run("-z", "say hi")
	if code != 0 {
		t.Fatalf("exit %d stderr=%q stdout=%q", code, se, so)
	}
	var req struct {
		Messages []struct{ Role, Content string } `json:"messages"`
	}
	if err := json.Unmarshal(captured, &req); err != nil {
		t.Fatalf("request json: %v", err)
	}
	if len(req.Messages) == 0 || req.Messages[0].Role != "system" {
		t.Fatal("missing system message")
	}
	sys := req.Messages[0].Content
	if !strings.Contains(sys, skills.OneshotGuidance) {
		t.Fatalf("oneshot skills guidance missing from system prompt")
	}
	if !strings.Contains(sys, "  - fixture-skill: A live-scan typography fixture") {
		t.Fatalf("live skill row missing from system prompt:\n%s", sys)
	}
	// A live tree replaces the P4a snapshot (hermes-agent is not in this fixture).
	if strings.Contains(sys, "- hermes-agent:") {
		t.Fatal("P4a snapshot leaked into a live skills tree")
	}
	if strings.Contains(so, "sk-test") || strings.Contains(se, "sk-test") {
		t.Fatal("API key leaked to output")
	}
}
