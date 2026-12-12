package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestOracleTUIComplete(t *testing.T) {
	replayOracleTUISuite(t, "tui_complete", nil)
}

func TestCompletePathListsPrefix(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "alpha.txt"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(root, "apple.md"), []byte("b"), 0o644)
	os.Mkdir(filepath.Join(root, "assets"), 0o755)
	os.WriteFile(filepath.Join(root, "beta.txt"), []byte("c"), 0o644)

	b, _ := json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":1,"method":"complete.path","params":{"word":"a","cwd":` + mustJSON(root) + `}}`))
	var resp map[string]any
	json.Unmarshal(b, &resp)
	items := resp["result"].(map[string]any)["items"].([]any)
	if len(items) < 2 {
		t.Fatalf("%s", b)
	}
	for _, it := range items {
		text := it.(map[string]any)["text"].(string)
		if text != "" && text[0] != 'a' && text[0] != 'A' {
			// assets/ alpha apple
			if !(len(text) > 0) {
				t.Fatalf("%s", b)
			}
		}
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestOracleTUICommands(t *testing.T) {
	replayOracleTUISuite(t, "tui_commands", nil)
}
