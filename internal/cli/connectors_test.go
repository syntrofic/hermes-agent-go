package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

func connectorTestPortal(t *testing.T, server *httptest.Server) string {
	t.Helper()
	dir := gatewayHome(t)
	t.Setenv("CONNECTOR_GATEWAY_URL", server.URL)
	t.Setenv("HERMES_PORTAL_BASE_URL", server.URL)
	t.Setenv("HERMES_ANON_API_SECRET", "")
	t.Setenv("TOOL_GATEWAY_USER_TOKEN", "TESTONLY."+base64.RawURLEncoding.EncodeToString([]byte(`{"managed_tools":true}`))+".local")
	old := connectorPollDelay
	connectorPollDelay = time.Millisecond
	t.Cleanup(func() { connectorPollDelay = old })
	return dir
}

func TestConnectorsMatchOfficial(t *testing.T) {
	data, err := os.ReadFile("testdata/connectors.json")
	var cases struct {
		Accounts, Catalog []map[string]any
		Cases             []struct {
			Argv           []string
			Enabled        bool
			Status         int
			Calls          [][]string
			Stdout, Stderr string
		}
	}
	if err != nil || json.Unmarshal(data, &cases) != nil || len(cases.Cases) == 0 {
		t.Fatal("invalid offline connector oracle")
	}
	for _, tc := range cases.Cases {
		t.Run(fmt.Sprint(tc.Argv, tc.Enabled), func(t *testing.T) {
			calls := make(chan []string, 8)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !tc.Enabled || r.Header.Get("Authorization") != "Bearer "+os.Getenv("TOOL_GATEWAY_USER_TOKEN") {
					t.Error("request bypassed connector gate")
					w.WriteHeader(401)
					return
				}
				var payload map[string]any
				if r.Method == "PATCH" || r.Method == "POST" {
					if json.NewDecoder(r.Body).Decode(&payload) != nil {
						t.Error("invalid payload")
						w.WriteHeader(400)
						return
					}
				}
				switch {
				case r.Method == "GET" && r.URL.Path == "/v1/connectors":
					if r.URL.Query().Get("limit") != "50" {
						t.Error("wrong list page limit")
					}
					if r.URL.Query().Get("cursor") == "next +" {
						json.NewEncoder(w).Encode(map[string]any{"items": cases.Catalog[1:]})
					} else {
						json.NewEncoder(w).Encode(map[string]any{"items": cases.Catalog[:1], "nextCursor": "next +"})
					}
				case r.Method == "GET" && r.URL.Path == "/api/v1/connectors/accounts":
					json.NewEncoder(w).Encode(map[string]any{"accounts": cases.Accounts})
				case r.Method == "POST" && r.URL.Path == "/v1/connectors/connections":
					app := payload["connectors"].([]any)[0].(string)
					action := "connect"
					name, _ := payload["alias"].(string)
					if payload["reinitiate"] == true {
						action = "reconnect"
						if name != "" {
							t.Error("repair must be addressed by account ID")
						}
						name, _ = payload["connectionId"].(string)
					}
					calls <- []string{action, app, name}
					fmt.Fprintf(w, `{"results":[{"connector":%q,"status":"active"}]}`, app)
				case (r.Method == "PATCH" || r.Method == "DELETE") && strings.HasPrefix(r.URL.Path, "/api/v1/connectors/accounts/"):
					id := strings.TrimPrefix(r.URL.Path, "/api/v1/connectors/accounts/")
					if id == "mail/work" && !strings.HasSuffix(r.URL.EscapedPath(), "/mail%2Fwork") {
						t.Error("account ID not escaped")
					}
					app := "gmail"
					if id == "repo" {
						app = "github"
					}
					if r.Method == "PATCH" {
						name, _ := payload["alias"].(string)
						calls <- []string{"rename", id, name}
						fmt.Fprintf(w, `{"connectionId":%q,"connector":%q,"alias":%q}`, id, app, name)
					} else {
						calls <- []string{"delete", id}
						fmt.Fprintf(w, `{"connectionId":%q,"connector":%q,"status":"removed"}`, id, app)
					}
				default:
					t.Error("unexpected connector call")
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()
			dir := connectorTestPortal(t, srv)
			if !tc.Enabled {
				if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("tools:\n  connectors:\n    enabled: false\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			rc, so, se := run(tc.Argv...)
			if len(calls) != len(tc.Calls) {
				t.Errorf("wrong number of mutations: %d, want %d", len(calls), len(tc.Calls))
			} else {
				for _, want := range tc.Calls {
					if got := <-calls; !slices.Equal(got, want) {
						t.Errorf("got %v, want %v", got, want)
					}
				}
			}
			if rc != tc.Status || so != tc.Stdout || se != tc.Stderr {
				t.Errorf("got %d %q %q, want %d %q %q", rc, so, se, tc.Status, tc.Stdout, tc.Stderr)
			}
		})
	}
}

func TestConnectorsGuestAndWatcher(t *testing.T) {
	var created, exchanged, initiated, polled atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/anonymous/") {
			if r.Method != "POST" || r.Header.Get("Authorization") != "" {
				t.Error("bad guest request")
			}
		} else if r.Header.Get("Authorization") != "Bearer TESTONLY_grant" {
			t.Error("wrong grant")
		}
		switch r.URL.Path {
		case "/api/anonymous/create":
			created.Add(1)
			fmt.Fprint(w, `{"token":"anon_TESTONLY_private","user_id":"test","idle_ttl_days":2}`)
		case "/api/anonymous/token":
			exchanged.Add(1)
			var payload map[string]any
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["token"] != "anon_TESTONLY_private" || payload["purpose"] != "connectors" {
				t.Error("wrong guest exchange")
			}
			fmt.Fprint(w, `{"access_token":"TESTONLY_grant","expires_in":3600}`)
		case "/v1/connectors/connections":
			initiated.Add(1)
			fmt.Fprint(w, `{"results":[{"connector":"github","status":"initiated","connectionId":"id","connectUrl":"https://login.invalid/fake"}]}`)
		case "/v1/connectors/accounts/id":
			n := polled.Add(1)
			if n == 1 {
				w.WriteHeader(404)
				return
			}
			if n == 2 {
				fmt.Fprint(w, `{"connector":"github","connectionId":"id","status":"pending"}`)
				return
			}
			fmt.Fprint(w, `{"connector":"github","connectionId":"id","status":"active"}`)
		case "/api/v1/connectors/accounts":
			fmt.Fprint(w, `{"accounts":[]}`)
		default:
			t.Error("unexpected request")
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	connectorTestPortal(t, srv)
	t.Setenv("TOOL_GATEWAY_USER_TOKEN", "")
	if rc, _, _ := run("connectors", "accounts"); rc != 1 || created.Load() != 0 {
		t.Fatal("passive account read must not create a guest")
	}
	rc, o, e := run("connectors", "connect", "github")
	if rc != 0 || strings.Contains(o+e, "TESTONLY") || o != "https://login.invalid/fake\nOpen this link in your browser to finish.\nGitHub is connected.\n" {
		t.Fatalf("bad watcher %d %q %q", rc, o, e)
	}
	if rc, _, _ := run("connectors", "accounts"); rc != 0 {
		t.Fatal("guest grant not reused")
	}
	if created.Load() != 1 || exchanged.Load() != 1 || initiated.Load() != 1 || polled.Load() != 3 {
		t.Fatal("incorrect guest or watcher lifecycle")
	}
	doc, err := oauth.DefaultStore().Load()
	if err != nil || authString(doc, "active_provider") != "" {
		t.Fatal("connector flow changed active inference provider")
	}
}

func TestConnectorsRejectRedirectAndConflict(t *testing.T) {
	var leaked atomic.Bool
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
	defer sink.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/connectors/accounts":
			fmt.Fprint(w, `{"accounts":[{"connector":"gmail","connectionId":"one","alias":"work","status":"active"}]}`)
		case "PATCH /api/v1/connectors/accounts/one":
			w.WriteHeader(409)
			fmt.Fprint(w, `{"message":"TESTONLY_private"}`)
		default:
			http.Redirect(w, r, sink.URL, 307)
		}
	}))
	defer srv.Close()
	connectorTestPortal(t, srv)
	if rc, o, e := run("connectors", "list"); rc != 1 || leaked.Load() || strings.Contains(o+e, "TESTONLY") {
		t.Fatal("unsafe redirect handling")
	}
	if rc, o, e := run("connectors", "rename", "gmail", "work", "--to", "home"); rc != 1 || !strings.Contains(e, "already used") || strings.Contains(o+e, "TESTONLY") {
		t.Fatal("conflict handling")
	}
}
