package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/server"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestDashboardSessionEdits(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprintf("owner=%v", live), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("HERMES_HOME", dir)
			t.Setenv("HERMES_TUI_GATEWAY_URL", "ws://127.0.0.1:1")
			if live {
				o, err := gatewayattach.StartRuntime(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer o.Stop()
			}
			s, err := server.Listen(server.Options{Token: "test-only", MutateSession: dashboardSessionEdit})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			client := http.Client{Timeout: 15 * time.Second}
			call := func(method, path, payload string, want int) map[string]any {
				t.Helper()
				req, err := http.NewRequest(method, "http://"+s.Addr()+"/api/sessions/"+path, bytes.NewBufferString(payload))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", "application/json")
				if want != 401 {
					req.Header.Set(server.SessionHeaderName, "test-only")
				}
				res, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				var out map[string]any
				if err = json.NewDecoder(res.Body).Decode(&out); err != nil || res.StatusCode != want {
					t.Fatalf("%s %s: want %d got %d %v %v", method, path, want, res.StatusCode, out, err)
				}
				return out
			}
			call("PATCH", "sample", `{"title":"first"}`, 401)
			call("PATCH", "sample", `{"title":"first"}`, 409)
			seed := `{"request_id":"seed-id","expected_revision":0,"sessions":[{"id":"sample","source":"cli","messages":[{"role":"user","content":"Hello"}]}]}`
			out := call("POST", "import", seed, 200)
			if out["revision"] != float64(1) || out["imported"] != float64(1) {
				t.Fatal(out)
			}
			patch := `{"request_id":"update-id","expected_revision":1,"title":"next","pinned":true}`
			for range 2 {
				out = call("PATCH", "sample", patch, 200)
				if out["title"] != "next" || out["revision"] != float64(2) {
					t.Fatal(out)
				}
			}
			call("PATCH", "sample", `{"request_id":"update-id","expected_revision":1,"title":"changed"}`, 409)
			call("PATCH", "sample", `{"request_id":"stale-id","expected_revision":1,"title":"changed"}`, 409)
			if out = call("GET", "sample/mutation-snapshot", "", 200); out["runtime_revision"] != float64(2) {
				t.Fatal(out)
			}
			db, err := store.Open(store.DefaultPath(dir))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			lease, err := db.BeginResumeTurn("sample")
			if err != nil {
				t.Fatal(err)
			}
			call("DELETE", "sample?expected_revision=2&request_id=held", "", 409)
			if err = lease.Release(); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "sessions", "sample.json")
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				call("DELETE", "sample?expected_revision=2&request_id=remove", "", 200)
			}
			if _, err = os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("residual session file")
			}
			if out = call("GET", "sample/mutation-snapshot", "", 200); out["exists"] != false {
				t.Fatal(out)
			}
		})
	}
}
