package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOracleJSONMaskWatch(t *testing.T) {
	hh := t.TempDir()
	os.MkdirAll(filepath.Join(hh, "d"), 0o755)
	os.WriteFile(filepath.Join(hh, "d", "a.json"), []byte(`{"u1":{"user_name":"x","approved_at":1.5},"list":[{"created_at":3}]}`), 0o600)
	got := normJSON(oracleJSONMask(hh, "d/a.json|approved_at|created_at"))
	want := normJSON(map[string]any{"mode": "0o600", "json": map[string]any{
		"u1":   map[string]any{"user_name": "x", "approved_at": "<MASK>"},
		"list": []any{map[string]any{"created_at": "<MASK>"}},
	}})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if oracleJSONMask(hh, "missing.json|x") != nil {
		t.Fatal("missing file must be nil")
	}
}
