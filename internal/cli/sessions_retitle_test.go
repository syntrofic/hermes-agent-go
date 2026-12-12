package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionsRetitleSkillsMatchesOfficial(t *testing.T) {
	body, err := os.ReadFile("../../testdata/golden/session_titles.json")
	if err != nil {
		t.Fatal(err)
	}
	var oracle struct {
		Rows   [][]string
		Prompt string
		Cases  []struct {
			Args, Inputs []string
			Stdout       string
			Code         int
			Titles       map[string]string
		}
	}
	if err = json.Unmarshal(body, &oracle); err != nil || len(oracle.Cases) != 4 || len(oracle.Rows) != 4 {
		t.Fatalf("oracle %v", err)
	}
	home := fixtureHome(t)
	var mu sync.Mutex
	inputs := []string{}
	responses := map[string]string{}
	for i, snippet := range oracle.Cases[2].Inputs {
		responses[snippet] = oracle.Rows[len(oracle.Rows)-i-1][3]
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model       string
			Messages    []struct{ Role, Content string }
			Format      struct{ Type string } `json:"response_format"`
			MaxTokens   int                   `json:"max_tokens"`
			Temperature *float64
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "title-model" || req.Format.Type != "json_schema" || req.MaxTokens != 512 || req.Temperature != nil || len(req.Messages) != 2 || req.Messages[0].Content != oracle.Prompt {
			t.Errorf("title transport: %+v %v", req, err)
			w.WriteHeader(400)
			return
		}
		snippet := req.Messages[1].Content
		mu.Lock()
		inputs = append(inputs, snippet)
		mu.Unlock()
		if _, ok := responses[snippet]; !ok {
			t.Errorf("unexpected snippet: %q", snippet)
		}
		text, _ := json.Marshal(map[string]string{"title": responses[snippet]})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(text)}}}})
	}))
	defer srv.Close()
	setMockEndpoint(t, srv.URL)
	cfg := fmt.Sprintf("auxiliary:\n  title_generation:\n    provider: custom\n    model: title-model\n    api_key: mock-title-key\n    base_url: %s\n", srv.URL)
	if err = os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(store.DefaultPath(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i, tc := range oracle.Cases {
		if i == 1 {
			for n, row := range oracle.Rows {
				if _, err = db.SQL.Exec("INSERT INTO sessions(id,source,title,started_at,message_count) VALUES(?,'cli',?,?,1)", row[0], row[1], 1710000000+n); err != nil {
					t.Fatal(err)
				}
				if _, err = db.SQL.Exec("INSERT INTO messages(session_id,role,content,timestamp) VALUES(?,'user',?,1710000005)", row[0], row[2]); err != nil {
					t.Fatal(err)
				}
			}
		}
		code, out, stderr := run(append([]string{"sessions"}, tc.Args...)...)
		mu.Lock()
		got := inputs
		inputs = []string{}
		mu.Unlock()
		if code != tc.Code || out != tc.Stdout || stderr != "" || !reflect.DeepEqual(got, tc.Inputs) {
			t.Fatalf("%v code %d: %q %q inputs=%q want=%q", tc.Args, code, out, stderr, got, tc.Inputs)
		}
		for id, want := range tc.Titles {
			if title, err := db.GetTitle(id); err != nil || title != want {
				t.Fatalf("incorrect persisted title %s got %q want %q %v", id, title, want, err)
			}
		}
	}
}
