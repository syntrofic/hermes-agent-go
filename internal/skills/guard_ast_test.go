package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOracleGuardAST(t *testing.T) {
	data, err := os.ReadFile("../../testdata/golden/oracle/skills_ast.json")
	if err != nil {
		t.Fatal(err)
	}
	var tc struct {
		Fixtures map[string]string
		Findings [][]any
		Report   string
	}
	if err := json.Unmarshal(data, &tc); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for rel, src := range tc.Fixtures {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var expected []ASTFinding
	for _, f := range tc.Findings {
		expected = append(expected, ASTFinding{File: f[0].(string), Line: int(f[1].(float64)), PatternID: f[2].(string), Desc: f[3].(string)})
	}
	got := ASTScanPath(root)
	if !reflect.DeepEqual(expected, got) {
		t.Fatalf("got %#v\nwant %#v", got, expected)
	}
	if report := FormatASTReport(got, "demo"); report != tc.Report {
		t.Fatalf("got %s\nwant %s", report, tc.Report)
	}
	if direct := ASTScanPath(filepath.Join(root, "main.py")); !reflect.DeepEqual(direct, expected[2:]) {
		t.Fatal(direct)
	}
	for _, name := range []string{"bad.py", "helpers/ignored.txt", "missing.py"} {
		if f := ASTScanPath(filepath.Join(root, name)); len(f) > 0 {
			t.Fatalf("%s: %#v", name, f)
		}
	}
}

func TestGuardASTNoExecution(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "fixture.py")
	marker := filepath.Join(root, "unexpected")
	if err := os.WriteFile(file, []byte("open('"+marker+"','w')\n"+"a"+strings.Repeat(".x", 5000)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ASTScanPath(file)
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatal("audited code ran")
	}
}
