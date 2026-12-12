package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestProjectMatchOfficial(t *testing.T) {
	root := t.TempDir()
	hh := filepath.Join(root, ".hermes")
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", hh)
	t.Setenv("HERMES_KANBAN_HOME", hh)
	t.Setenv("COLUMNS", "100")
	data, err := os.ReadFile("../../testdata/golden/oracle/project.json")
	if err != nil {
		t.Fatal(err)
	}
	var steps []struct {
		Argv           []string
		Code           int
		Stdout, Stderr string
		State          map[string]any
	}
	if err = json.Unmarshal(data, &steps); err != nil {
		t.Fatal(err)
	}
	if len(steps) == 0 {
		t.Fatal("missing project steps")
	}
	ids := map[string]string{}
	re := regexp.MustCompile(`p_[0-9a-f]{8}`)
	normalize := func(s string) string {
		return re.ReplaceAllStringFunc(strings.ReplaceAll(s, root, "<HOME>"), func(id string) string {
			if _, ok := ids[id]; !ok {
				ids[id] = fmt.Sprintf("<ID%d>", len(ids))
			}
			return ids[id]
		})
	}
	for i, step := range steps {
		code, out, stderr := run(step.Argv...)
		out, stderr = normalize(out), normalize(stderr)
		if code != step.Code || out != step.Stdout || stderr != step.Stderr {
			t.Fatalf("step %d %q\ngot %d %q %q\nwant %d %q %q", i, step.Argv, code, out, stderr, step.Code, step.Stdout, step.Stderr)
		}
		state := map[string]any{}
		if _, err := os.Stat(filepath.Join(hh, "projects.db")); err == nil {
			for table, cols := range map[string]string{
				"projects":        "id,slug,name,description,icon,color,board_slug,primary_path,archived",
				"project_folders": "project_id,path,label,is_primary",
				"project_meta":    "key,value",
			} {
				state[table] = oracleWatched(t, hh, "sql:projects.db|SELECT "+cols+" FROM "+table+" ORDER BY rowid")
			}
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		got, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		var normalized map[string]any
		if err = json.Unmarshal([]byte(normalize(string(got))), &normalized); err != nil {
			t.Fatal(err)
		}
		got, _ = json.Marshal(normalized)
		want, _ := json.Marshal(step.State)
		if string(got) != string(want) {
			t.Fatalf("step %d %q\ngot %s\nwant %s", i, step.Argv, got, want)
		}
	}
}
