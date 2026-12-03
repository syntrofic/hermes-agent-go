package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

type previewRedactGolden struct {
	Force []struct {
		ID       string `json:"id"`
		Input    string `json:"input"`
		Force    string `json:"force"`
		FileRead string `json:"file_read"`
	} `json:"force"`
	BrowserType []struct {
		ID       string `json:"id"`
		Text     string `json:"text"`
		Preview  string `json:"preview"`
		Title    string `json:"title"`
		ArgsText string `json:"args_text"`
	} `json:"browser_type"`
	BrowserExec []struct {
		ID           string          `json:"id"`
		Code         string          `json:"code"`
		Masked       string          `json:"masked"`
		PreviewMax0  string          `json:"preview_max0"`
		PreviewMax80 string          `json:"preview_max80"`
		Keeps        map[string]bool `json:"keeps"`
	} `json:"browser_exec"`
}

func loadPreviewRedactGolden(t *testing.T) previewRedactGolden {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "official_preview_redact.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g previewRedactGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func typographyEq(t *testing.T, id, got, want, secret string) {
	t.Helper()
	if secret != "" && strings.Contains(secret, "TESTONLY") && strings.Contains(got, secret) {
		t.Fatalf("%s: fixture typography leaked", id)
	}
	if got != want {
		t.Fatalf("%s: typography mismatch", id)
	}
}

func TestOfficialForceRedactTypography(t *testing.T) {
	g := loadPreviewRedactGolden(t)
	if len(g.Force) == 0 {
		t.Fatal("empty force goldens")
	}
	for _, row := range g.Force {
		t.Run(row.ID, func(t *testing.T) {
			got := tools.RedactSensitiveTextForce(row.Input)
			typographyEq(t, row.ID+"/force", got, row.Force, row.Input)
			// file-read sentinel typography stays on the P5b path
			fileGot := tools.RedactSensitiveTextFileRead(row.Input)
			typographyEq(t, row.ID+"/file_read", fileGot, row.FileRead, row.Input)
		})
	}
}

func TestOfficialBrowserTypePreviewRedacts(t *testing.T) {
	g := loadPreviewRedactGolden(t)
	for _, row := range g.BrowserType {
		t.Run(row.ID, func(t *testing.T) {
			args := map[string]any{"ref": "@e3", "text": row.Text}
			orig := row.Text
			typographyEq(t, row.ID+"/preview", buildToolPreview("browser_type", args, 80), row.Preview, orig)
			typographyEq(t, row.ID+"/title", buildToolTitle("browser_type", args), row.Title, orig)
			safe := redactToolArgsForDisplay("browser_type", args)
			got, _ := safe["text"].(string)
			typographyEq(t, row.ID+"/args", got, row.ArgsText, orig)
			if args["text"] != orig {
				t.Fatalf("%s: mutated caller args", row.ID)
			}
			if ref, _ := safe["ref"].(string); ref != "@e3" {
				t.Fatalf("%s: ref typography", row.ID)
			}
		})
	}
}

func TestOfficialBrowserExecTypedTextNeverReachesDisplay(t *testing.T) {
	g := loadPreviewRedactGolden(t)
	if len(g.BrowserExec) == 0 {
		t.Fatal("empty browser_exec goldens")
	}
	for _, row := range g.BrowserExec {
		t.Run(row.ID, func(t *testing.T) {
			secret := "TESTONLY-Correct!"
			gotMask := tools.MaskTypedBrowserText(row.Code)
			typographyEq(t, row.ID+"/mask", gotMask, row.Masked, secret)
			args := map[string]any{"code": row.Code}
			safe := redactToolArgsForDisplay("browser_exec", args)
			gotArgs, _ := safe["code"].(string)
			typographyEq(t, row.ID+"/args", gotArgs, row.Masked, secret)
			if args["code"] != row.Code {
				t.Fatalf("%s: mutated caller args", row.ID)
			}
			typographyEq(t, row.ID+"/preview0", buildToolPreview("browser_exec", args, 0), row.PreviewMax0, secret)
			typographyEq(t, row.ID+"/preview80", buildToolPreview("browser_exec", args, 80), row.PreviewMax80, secret)
			for label, ok := range row.Keeps {
				if ok && !strings.Contains(gotArgs, keepNeedle(label)) {
					t.Fatalf("%s: missing kept typography %s", row.ID, label)
				}
			}
		})
	}
}

func keepNeedle(label string) string {
	switch label {
	case "url":
		return "https://example.com/login"
	case "search_page":
		return "text='Search page'"
	case "selector":
		return "input[type=password]:not(.x)"
	case "admin_cmp":
		return ".value == 'admin'"
	default:
		return label
	}
}

func TestOfficialBrowserExecWalkFallbackMasksAllLiterals(t *testing.T) {
	// Official typography when the AST walk cannot finish: every string
	// literal in the snippet is masked (including comment quotes).
	var b strings.Builder
	b.WriteString("# don't echo the password\rcss = ")
	for i := 0; i < 900; i++ {
		if i > 0 {
			b.WriteString(" + ")
		}
		b.WriteString("'.c")
		b.WriteString(itoa(i))
		b.WriteString("{}'")
	}
	b.WriteString("\rfill_input('#password', 'TESTONLY-Correct!')\r")
	code := b.String()
	got := tools.MaskTypedBrowserText(code)
	if strings.Contains(got, "TESTONLY-Correct!") {
		t.Fatal("walk fallback leaked fixture typography")
	}
	if !strings.Contains(got, "fill_input('***', '***')") {
		t.Fatal("walk fallback typing typography")
	}
	if !strings.HasPrefix(got, "# don***") {
		t.Fatal("walk fallback comment typography")
	}
	if strings.Contains(got, "'.c0{}'") {
		t.Fatal("walk fallback left a source literal")
	}
	args := map[string]any{"code": code}
	preview := buildToolPreview("browser_exec", args, 80)
	if strings.Contains(preview, "TESTONLY-Correct!") {
		t.Fatal("walk fallback preview leaked fixture typography")
	}
	if !strings.HasPrefix(preview, "don***") {
		t.Fatal("walk fallback preview typography")
	}
}

func TestP5bRedactGoldensUnchangedFromPreviewForcePath(t *testing.T) {
	// Guard: official file-read masks stay on the P5b path (already covered
	// by internal/tools TestRedactGoldens). This only checks that a force
	// preview mask is not the file-read sentinel for the same TESTONLY token.
	token := "xoxb-TESTONLY-token-aaaa"
	force := tools.RedactSensitiveTextForce(token)
	file := tools.RedactSensitiveTextFileRead(token)
	if force == file {
		t.Fatal("force typography collapsed onto file-read sentinel")
	}
	if !strings.Contains(file, "«redacted:") {
		t.Fatal("file-read typography")
	}
	if !strings.Contains(force, "...") {
		t.Fatal("force typography")
	}
}
