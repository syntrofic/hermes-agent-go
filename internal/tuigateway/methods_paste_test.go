package tuigateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestOracleTUIPaste(t *testing.T) {
	replayOracleTUISuite(t, "tui_paste", func(t *testing.T, env oracleTUIEnv) { resetPasteCounter() })
}

func TestPasteCollapseWritesExactText(t *testing.T) {
	hh := t.TempDir()
	t.Setenv("HERMES_HOME", hh)
	resetPasteCounter()
	text := "ünïcode ✓\r\nline2\n"
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "paste.collapse", "params": map[string]any{"text": text}})
	resp, _ := json.Marshal(HandleLine(string(b)))
	var r struct {
		Result pasteCollapseResult `json:"result"`
	}
	json.Unmarshal(resp, &r)
	if r.Result.Lines != 3 || filepath.Dir(r.Result.Path) != filepath.Join(hh, "pastes") {
		t.Fatalf("%s", resp)
	}
	got, err := os.ReadFile(r.Result.Path)
	if err != nil || string(got) != text {
		t.Fatalf("%q %v", got, err)
	}
	st, _ := os.Stat(r.Result.Path)
	if st.Mode().Perm()&0o600 != 0o600 {
		t.Fatal(st.Mode())
	}
}
