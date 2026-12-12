package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func TestOneshotKanbanToolset(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".hermes")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_KANBAN_HOME", home)
	t.Setenv("HERMES_KANBAN_TASK", "")
	t.Setenv("HERMES_KANBAN_BOARD", "")
	t.Setenv("HERMES_KANBAN_DB", "")
	t.Setenv("HERMES_DELEGATED_CHILD_CONTEXT", "")
	t.Setenv("OPENAI_API_KEY", "TESTONLY")
	if nameIn("kanban_list", oneshotToolNames("")) {
		t.Fatal("unrequested toolset exposed")
	}
	var requests []map[string]any
	client, srv := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests = append(requests, body)
		if len(requests) == 1 {
			writeSSE(w, sseTool("board1", "kanban_create", `{"title":"Demo","assignee":"builder"}`)...)
			return
		}
		writeSSE(w, sseText("done", "stop"))
	})
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("model:\n  default: mock-model\n  provider: openai\n  base_url: "+srv.URL+"/v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	code := RunOneshot(context.Background(), io.Discard, &stderr, OneshotOpts{Query: "create card", Model: "mock-model", BaseURL: srv.URL + "/v1", APIKey: "TESTONLY", Toolsets: "kanban", Client: client})
	if code != 0 || len(requests) != 2 {
		t.Fatalf("exit %d requests %d %s", code, len(requests), stderr.String())
	}
	offered := requests[0]["tools"].([]any)
	for _, item := range offered {
		f := item.(map[string]any)["function"].(map[string]any)
		if !strings.HasPrefix(f["name"].(string), "kanban_") {
			t.Fatalf("unexpected tool %s", f["name"])
		}
	}
	tasks, err := kanban.ListTasks(kanban.ListTaskOpts{})
	if err != nil || len(tasks) != 1 || tasks[0].Title != "Demo" || len(offered) == 0 {
		t.Fatalf("task write %v %v", tasks, err)
	}
	t.Setenv("HERMES_KANBAN_TASK", tasks[0].ID)
	subset := oneshotToolNames("kanban")
	if nameIn("kanban_list", subset) || nameIn("kanban_unblock", subset) || !nameIn("kanban_complete", subset) {
		t.Fatal(subset)
	}
}
