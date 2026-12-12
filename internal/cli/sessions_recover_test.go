package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSessionsRecoverMatchesOfficial(t *testing.T) {
	body, err := os.ReadFile("../../testdata/golden/sessions_recovery.json")
	if err != nil {
		t.Fatal(err)
	}
	root := fixtureHome(t)
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	var cases []struct {
		Args   []string
		Code   int
		Stdout string
		Report map[string]any
	}
	if err = json.Unmarshal(bytes.ReplaceAll(body, []byte("$ROOT"), []byte(root)), &cases); err != nil || len(cases) != 10 {
		t.Fatalf("oracle: %v", err)
	}
	original, err := os.ReadFile("state.db")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("source.db", original, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		code, so, se := run(append([]string{"sessions"}, tc.Args...)...)
		if code != tc.Code || so != tc.Stdout || se != "" {
			t.Fatalf("args %q code=%d want=%d stderr=%q\ngot %q\nwant %q", tc.Args, code, tc.Code, se, so, tc.Stdout)
		}
		if tc.Report == nil {
			continue
		}
		_, tail, _ := strings.Cut(so, "Recovery report: ")
		path, _, _ := strings.Cut(tail, "\n")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err = json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got["source_fingerprint"] == nil || got["disk_space"] == nil {
			t.Fatal("missing fingerprint or disk preflight")
		}
		delete(got, "source_fingerprint")
		delete(got, "disk_space")
		for k, want := range tc.Report {
			if !reflect.DeepEqual(got[k], want) {
				if a, ok := want.(map[string]any); ok {
					b, _ := got[k].(map[string]any)
					for name, value := range a {
						if !reflect.DeepEqual(b[name], value) {
							t.Fatalf("args %q %s.%s got %#v want %#v", tc.Args, k, name, b[name], value)
						}
					}
				}
				t.Fatalf("args %q %s got %#v want %#v", tc.Args, k, got[k], want)
			}
		}
		if len(got) != len(tc.Report) {
			t.Fatal("extra report fields")
		}
	}
	for _, file := range []string{"source.db", "state.db"} {
		current, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(current, original) {
			t.Fatalf("original %s changed: %v", file, err)
		}
	}
	if _, err := os.Stat("source.db-wal"); !os.IsNotExist(err) {
		t.Fatal("source opened for writes")
	}
}
