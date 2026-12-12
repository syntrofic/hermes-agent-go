package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/learning"
)

func TestLearningEndpoints(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HOME", root)
	t.Setenv("HERMES_BUNDLED_SKILLS", filepath.Join(root, "builtin"))
	other := filepath.Join(root, "profiles", "work")
	for _, dir := range []string{root, other} {
		if err := os.MkdirAll(filepath.Join(dir, "memories"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "memories", "MEMORY.md"), []byte(filepath.Base(dir)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mux := (&Server{token: "test-only"}).Handler()
	call := func(method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/learning/"+path, strings.NewReader(body))
		if want != 401 {
			r.Header.Set(SessionHeaderName, "test-only")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	call("GET", "graph", "", 401)
	call("DELETE", "node", "", 401)
	call("POST", "graph", "", 405)
	call("GET", "node", "", 422)
	call("GET", "graph?profile=absent", "", 404)
	call("GET", "graph?profile=..", "", 400)
	var graph learning.Graph
	raw := call("GET", "graph?profile=work", "", 200)
	if err := json.Unmarshal([]byte(raw), &graph); err != nil || len(graph.Nodes) != 1 || graph.Nodes[0].Label != "work" {
		t.Fatal(err, raw)
	}
	id := graph.Nodes[0].ID
	if val := call("GET", "node?id="+id+"&profile=work", "", 200); !strings.Contains(val, "work") {
		t.Fatal(val)
	}
	call("GET", "node?id="+id, "", 404)
	call("PUT", "node?profile=work", `{"id":"`+id+`"}`, 422)
	call("PUT", "node?profile=work", `{"id":"`+id+`","content":"new"}`, 200)
	call("DELETE", "node?profile=work", `{"id":"`+id+`"}`, 400)
	call("DELETE", "node?profile=default", `{"profile":"work","id":"memory:memory:0"}`, 200)
	if b, err := os.ReadFile(filepath.Join(root, "memories", "MEMORY.md")); err != nil || string(b) != filepath.Base(root) {
		t.Fatal(err, string(b))
	}
	if b, err := os.ReadFile(filepath.Join(other, "memories", "MEMORY.md")); err != nil || len(b) != 0 {
		t.Fatal(err, string(b))
	}
}
