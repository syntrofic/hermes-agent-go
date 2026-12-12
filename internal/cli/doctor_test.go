package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDoctorReadOnlyAndSafeFix(t *testing.T) {
	cfg := setupWizardTest(t)
	dir := filepath.Dir(cfg)
	t.Setenv("FIRECRAWL_API_KEY", "")
	t.Setenv("FAL_KEY", "")
	rc, out, e := run("doctor")
	if rc != 1 || !strings.Contains(out, "Hermes Doctor") || !strings.Contains(out, "to create .env") || e != "" {
		t.Fatalf("empty profile diagnosis failed (%d) %s", rc, e)
	}
	for _, file := range []string{"config.yaml", ".env", "auth.json", "state.db"} {
		if _, err := os.Stat(filepath.Join(dir, file)); !os.IsNotExist(err) {
			t.Fatalf("read-only check created %s", file)
		}
	}
	rc, out, e = run("doctor", "--fix")
	if rc != 0 || !strings.Contains(out, "Fixed ") {
		t.Fatalf("repair failed (%d) %s %s", rc, out, e)
	}
	for _, file := range []string{"config.yaml", ".env", "SOUL.md", "sessions", "logs", "skills", "memories", "cron"} {
		if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
			t.Error(err)
		}
	}
	st, err := os.Stat(filepath.Join(dir, ".env"))
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("private environment file missing or inaccessible")
	}
	if err := os.WriteFile(cfg, []byte("model:\n  provider: custom\n  default: demo\n  base_url: http://127.0.0.1:1/v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	rc, out, e = run("doctor", "--fix")
	if rc != 0 || !strings.Contains(out, "All checks passed") {
		t.Fatalf("idempotent rerun failed (%d) %s %s", rc, out, e)
	}
	after, err := os.ReadFile(cfg)
	if err != nil || string(after) != string(before) {
		t.Fatal("unexpected clobber of configured model")
	}
}

func TestDoctorLiveMetadataOnly(t *testing.T) {
	path := setupWizardTest(t)
	if err := os.WriteFile(path, []byte("model:\n  provider: custom\n  default: demo\n  base_url: http://127.0.0.1:1/v1\ntts:\n  provider: edge\nstt:\n  provider: local\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".env"), []byte("FIRECRAWL_API_KEY=TESTONLY_metadata\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAL_KEY", "")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer TESTONLY_metadata" {
			t.Error("expected authorized metadata GET")
		}
		http.Error(w, "TESTONLY_private_provider_response", 401)
	}))
	defer srv.Close()
	prev := doctorProbeEndpoint
	doctorProbeEndpoint = func(string) string { return srv.URL }
	t.Cleanup(func() { doctorProbeEndpoint = prev })
	if rc, out, e := run("doctor"); rc != 0 || calls.Load() != 0 || strings.Contains(out+e, "TESTONLY") {
		t.Fatal("static doctor called the network or leaked credential")
	}
	if rc, out, e := run("doctor", "--live"); rc != 1 || calls.Load() != 1 || strings.Contains(out+e, "TESTONLY") || !strings.Contains(out, "HTTP 401") {
		t.Fatalf("live probe wrong verdict, request count or credential disclosure (rc=%d count=%d)", rc, calls.Load())
	}
}

func TestDoctorInvalidYAMLNeverReplacesUserFile(t *testing.T) {
	path := setupWizardTest(t)
	original := "model: [TESTONLY_secret\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	rc, out, e := run("doctor", "--fix")
	if rc != 1 || strings.Contains(out+e, "TESTONLY") {
		t.Fatal("invalid YAML diagnosis failed or echoed a credential")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != original {
		t.Fatal("invalid YAML must be preserved for manual repair")
	}
}

func TestDoctorLiveMCPMetadata(t *testing.T) {
	path := setupWizardTest(t)
	t.Setenv("FAL_KEY", "")
	t.Setenv("FIRECRAWL_API_KEY", "")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			Method string
			ID     int
		}
		if json.NewDecoder(r.Body).Decode(&msg) != nil {
			t.Error("missing MCP message")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch msg.Method {
		case "initialize":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"capabilities":{}}}`, msg.ID)
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			calls.Add(1)
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"local","inputSchema":{"type":"object"}}]}}`, msg.ID)
		default:
			t.Error("unexpected RPC")
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	if err := os.WriteFile(path, []byte("model:\n  provider: custom\n  base_url: http://127.0.0.1:1\nmcp_servers:\n  demo:\n    url: "+srv.URL+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".env"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	rc, out, e := run("doctor", "--live")
	if rc != 0 || calls.Load() != 1 || !strings.Contains(out, "MCP: demo (1 tool(s))") {
		t.Fatalf("MCP metadata probe failed (%d, %s): %s", rc, e, out)
	}
}
