package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func securityFixtureServer(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	old := osvEndpoint
	server := httptest.NewServer(h)
	osvEndpoint = server.URL + "/v1"
	t.Cleanup(func() { osvEndpoint = old; server.Close() })
}

func TestSecurityAuditMatchOfficial(t *testing.T) {
	var cases struct {
		Files   map[string]string
		Venv    [][2]string
		IDs     map[string][]string
		Records map[string]json.RawMessage
		Cases   []struct {
			Argv           []string
			Code           int
			Stdout, Stderr string
			Queries        []any
		}
	}
	b, err := os.ReadFile("testdata/security_audit.json")
	if err != nil || json.Unmarshal(b, &cases) != nil || len(cases.Cases) == 0 {
		t.Fatal("invalid synthetic advisory oracle")
	}
	for _, tc := range cases.Cases {
		t.Run(strings.Join(tc.Argv, "_"), func(t *testing.T) {
			dir := gatewayHome(t)
			write := func(name, text string) {
				full := filepath.Join(dir, name)
				if os.MkdirAll(filepath.Dir(full), 0700) != nil || os.WriteFile(full, []byte(text), 0600) != nil {
					t.Fatal("write fixture")
				}
			}
			for k, v := range cases.Files {
				write(k, v)
			}
			for i, pkg := range cases.Venv {
				write(fmt.Sprintf("venv/lib/python3.14/site-packages/%d.dist-info/METADATA", i), "Metadata-Version: 2.3\nName: "+pkg[0]+"\nVersion: "+pkg[1]+"\n\n")
			}
			outside := t.TempDir()
			if os.WriteFile(filepath.Join(outside, "requirements.txt"), []byte("do-not-forward==0.1\n"), 0600) != nil {
				t.Fatal("write unrelated test metadata")
			}
			if err := os.Symlink(outside, filepath.Join(dir, "plugins", "outside")); err != nil {
				t.Fatal(err)
			}
			var batches atomic.Int32
			securityFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("private headers on public metadata request")
				}
				if r.URL.Path == "/v1/querybatch" && r.Method == "POST" {
					batches.Add(1)
					var body map[string][]any
					if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || !reflect.DeepEqual(body["queries"], tc.Queries) {
						t.Errorf("query inventory mismatch: %v", body)
						w.WriteHeader(400)
						return
					}
					var results []map[string]any
					for _, item := range tc.Queries {
						name := item.(map[string]any)["package"].(map[string]any)["name"].(string)
						var ids []map[string]string
						for _, id := range cases.IDs[name] {
							ids = append(ids, map[string]string{"id": id})
						}
						results = append(results, map[string]any{"vulns": ids})
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
					return
				}
				id := strings.TrimPrefix(r.URL.Path, "/v1/vulns/")
				if rec, ok := cases.Records[id]; ok && r.Method == "GET" {
					_, _ = w.Write(rec)
					return
				}
				t.Error("unexpected advisory request")
				w.WriteHeader(404)
			})
			rc, so, se := run(tc.Argv...)
			if rc != tc.Code || so != tc.Stdout || se != tc.Stderr {
				t.Errorf("got %d %q %q, want %d %q %q", rc, so, se, tc.Code, tc.Stdout, tc.Stderr)
			}
			if len(tc.Queries) == 0 && batches.Load() != 0 {
				t.Fatal("empty inventory sent to server")
			}
		})
	}
}

func TestSecurityAuditBatchAndFailure(t *testing.T) {
	dir := gatewayHome(t)
	var reads, batches atomic.Int32
	securityFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			reads.Add(1)
			w.WriteHeader(404)
			return
		}
		if batches.Add(1) > 2 {
			w.WriteHeader(503)
			return
		}
		var body struct{ Queries []any }
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Queries) > 1000 {
			t.Error("batch size")
		}
		rows := make([]any, len(body.Queries))
		rows[0] = map[string]any{"vulns": []map[string]string{{"id": "TEST-99"}}}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": rows})
	})
	var items []inventoryItem
	for i := range 1001 {
		items = append(items, inventoryItem{fmt.Sprintf("fixture-%d", i), "1", "PyPI", "plugin:demo"})
	}
	findings, err := securityAdvisories(items)
	if err != nil || len(findings) != 2 || findings[0].Severity != "UNKNOWN" || reads.Load() != 1 || batches.Load() != 2 {
		t.Fatal("batch detail fallback")
	}
	d := filepath.Join(dir, "plugins", "demo")
	if os.MkdirAll(d, 0700) != nil || os.WriteFile(filepath.Join(d, "requirements.txt"), []byte("fixture-one==1.2.3\n"), 0600) != nil {
		t.Fatal("fixture write")
	}
	if rc, _, e := run("security", "audit", "--skip-venv", "--skip-mcp"); rc != 2 || !strings.Contains(e, "audit failed: OSV batch query failed: HTTP Error 503") {
		t.Fatal("failed advisory query must never report a clean inventory")
	}
}
