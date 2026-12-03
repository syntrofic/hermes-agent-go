package prompt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var snapshotSurfaces = []struct {
	Name, Platform, Model string
	Code                  bool
}{
	{"cli.claude", "cli", "anthropic/claude-sonnet-4.5", false},
	{"cli.gpt", "cli", "openai/gpt-5", false},
	{"cli.gemini", "cli", "google/gemini-2.5-pro", false},
	{"cli.hermes", "cli", "nousresearch/hermes-4-405b", false},
	{"cli-code.claude", "cli", "anthropic/claude-sonnet-4.5", true},
	{"desktop.claude", "desktop", "anthropic/claude-sonnet-4.5", false},
	{"telegram.claude", "telegram", "anthropic/claude-sonnet-4.5", false},
	{"discord.claude", "discord", "anthropic/claude-sonnet-4.5", false},
	{"cron.claude", "cron", "anthropic/claude-sonnet-4.5", false},
}

func goldenRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "testdata", "golden", "prompt_surface")
}

func TestPromptSurfaceGoldens(t *testing.T) {
	root := goldenRoot(t)
	skills, err := os.ReadFile(filepath.Join(root, "skills_index.txt"))
	if err != nil {
		t.Fatal(err)
	}
	man, err := os.ReadFile(filepath.Join(root, "surfaces.json"))
	if err != nil {
		t.Fatal(err)
	}
	var surfaces map[string]struct {
		Tools []string `json:"tools"`
	}
	if err := json.Unmarshal(man, &surfaces); err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	sessionID := "20260115_120000_prompt_surface"
	skillsIndex := string(bytesTrimNewline(skills))

	if len(snapshotSurfaces) != 9 {
		t.Fatalf("surface table %d want 9", len(snapshotSurfaces))
	}
	for _, tc := range snapshotSurfaces {
		t.Run(tc.Name, func(t *testing.T) {
			info, ok := surfaces[tc.Name]
			if !ok {
				t.Fatalf("missing tools in surfaces.json")
			}
			cwd := "<HOME>/plain"
			if tc.Code {
				cwd = "<HOME>/code"
			}
			in := Input{
				Model:            tc.Model,
				Platform:         tc.Platform,
				SessionID:        sessionID,
				ToolNames:        info.Tools,
				SkillsIndex:      skillsIndex,
				Now:              fixed,
				TimezoneName:     "UTC",
				Location:         time.UTC,
				Home:             "<HOME>",
				HermesHome:       "<HERMES_HOME>",
				Cwd:              cwd,
				HostOS:           "<HOST_OS>",
				CodeWorkspace:    tc.Code,
				SkipContextFiles: true,
			}
			got := SnapshotText(BuildParts(in))
			want, err := os.ReadFile(filepath.Join(root, "prompts", tc.Name+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("prompt surface mismatch for %s\n--- got (%d) ---\n%s\n--- want (%d) ---\n%s",
					tc.Name, len(got), got, len(want), want)
			}
		})
	}
}

func bytesTrimNewline(b []byte) []byte {
	if len(b) > 0 && b[len(b)-1] == '\n' {
		return b[:len(b)-1]
	}
	return b
}

func TestBuildSystemPromptDropsEmptyContext(t *testing.T) {
	// Non-code CLI: context is empty, so the live prompt is stable + "\n\n" + volatile (no empty tier).
	parts := BuildParts(Input{
		Model: "nousresearch/hermes-4-405b", Platform: "cli",
		SkillsIndex: "SKILLS", Now: time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC),
		TimezoneName: "UTC", Location: time.UTC, Home: "<HOME>", HermesHome: "<HERMES_HOME>",
		Cwd: "<HOME>/plain", HostOS: "<HOST_OS>", ToolNames: []string{"skill_view", "skill_manage", "memory"},
	})
	if parts["context"] != "" {
		t.Fatalf("context should be empty, got %q", parts["context"])
	}
	full := BuildSystemPrompt(Input{
		Model: "nousresearch/hermes-4-405b", Platform: "cli",
		SkillsIndex: "SKILLS", Now: time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC),
		TimezoneName: "UTC", Location: time.UTC, Home: "<HOME>", HermesHome: "<HERMES_HOME>",
		Cwd: "<HOME>/plain", HostOS: "<HOST_OS>", ToolNames: []string{"skill_view", "skill_manage", "memory"},
	})
	if full != parts["stable"]+"\n\n"+parts["volatile"] {
		t.Errorf("join mismatch")
	}
}
