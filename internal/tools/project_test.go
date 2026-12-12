package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/projects"
)

func TestDesktopProjectMatchOfficial(t *testing.T) {
	root := t.TempDir()
	env := Env{Home: root, HermesHome: filepath.Join(root, ".hermes"), Cwd: root, ValidNames: []string{"desktop_project"}}
	data, err := os.ReadFile("../../testdata/golden/oracle/project_tools.json")
	if err != nil {
		t.Fatal(err)
	}
	var steps []struct {
		Args                 json.RawMessage
		Move                 any
		Task, Result, Active string
	}
	if err = json.Unmarshal(data, &steps); err != nil || len(steps) == 0 {
		t.Fatalf("load oracle %v", err)
	}
	idRe := regexp.MustCompile(`p_[0-9a-f]{8}`)
	ids := map[string]string{}
	normalize := func(v string) string {
		return idRe.ReplaceAllStringFunc(strings.ReplaceAll(v, root, "<HOME>"), func(id string) string {
			if ids[id] == "" {
				ids[id] = fmt.Sprintf("<ID%d>", len(ids))
			}
			return ids[id]
		})
	}
	for i, step := range steps {
		env.TaskID = step.Task
		env.MoveProject = nil
		if step.Move != nil {
			env.MoveProject = func(id, path, name string) (any, error) {
				if id != step.Task || !strings.HasPrefix(path, root+"/") || name == "" {
					t.Fatalf("wrong callback %q %q %q", id, path, name)
				}
				if step.Move == "error" {
					return nil, errors.New("fixture unavailable")
				}
				return step.Move, nil
			}
		}
		got := normalize(Dispatch("desktop_project", string(step.Args), env))
		if got != step.Result {
			t.Fatalf("step %d %s\ngot  %s\nwant %s", i, step.Args, got, step.Result)
		}
		s, err := projects.Open(env.HermesHome)
		if err != nil {
			t.Fatal(err)
		}
		active, err := s.ActiveID()
		s.Close()
		if err != nil || normalize(active) != step.Active {
			t.Fatalf("step %d active=%s want %s err=%v", i, active, step.Active, err)
		}
	}
	env.TaskID = "scoped"
	path := filepath.Join(root, "alpha", "src")
	env.ProjectWorkspace = &path
	if got := normalize(Dispatch("desktop_project", `{"action":"list"}`, env)); !strings.Contains(got, `"active_id": "<ID0>"`) {
		t.Fatal(got)
	}
	path = ""
	if got := Dispatch("desktop_project", `{"action":"list"}`, env); !strings.Contains(got, `"active_id": null`) {
		t.Fatal(got)
	}
}
