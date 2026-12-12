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

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
)

func isolateGatewayEnrollment(t *testing.T) {
	t.Helper()
	isolateAuthTestEnvironment(t)
	for _, k := range []string{"HERMES_MANAGED", "GATEWAY_RELAY_ENROLL_TOKEN", "GATEWAY_RELAY_URL", "GATEWAY_RELAY_IDP_TOKEN_URL", "GATEWAY_RELAY_IDP_CLIENT_ID", "GATEWAY_RELAY_IDP_CLIENT_SECRET", "GATEWAY_RELAY_IDP_SCOPE"} {
		t.Setenv(k, "")
	}
	t.Setenv("HERMES_SHARED_AUTH_DIR", t.TempDir())
}

func TestGatewayEnrollMatchOfficial(t *testing.T) {
	isolateGatewayEnrollment(t)
	replayOracleHomeSuite(t, "gateway_enroll.json")
}

func TestGatewayEnrollLoopback(t *testing.T) {
	for _, mode := range []string{"ambient", "form", "nous", "denied", "malformed", "partial"} {
		t.Run(mode, func(t *testing.T) {
			dir := gatewayHome(t)
			isolateGatewayEnrollment(t)
			var enrolled atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/idp":
					if mode == "form" {
						if r.Method != "POST" || r.FormValue("grant_type") != "client_credentials" || r.FormValue("scope") != "relay" || r.FormValue("client_secret") != "TESTONLY_form" {
							t.Error("bad idp grant")
						}
					} else if r.Method != "GET" || mode == "partial" {
						t.Error("unexpected ambient token call")
					}
					fmt.Fprint(w, `{"access_token":"TESTONLY_identity"}`)
				case "/relay/enroll":
					enrolled.Add(1)
					var req map[string]string
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req["enrollmentToken"] != "TESTONLY_once" || req["gatewayId"] != "gw-local" || r.Header.Get("Authorization") != "Bearer TESTONLY_identity" {
						t.Error("unexpected enrollment")
					}
					switch mode {
					case "denied":
						w.WriteHeader(403)
						fmt.Fprint(w, `{"error":"TESTONLY_identity"}`)
					case "malformed":
						fmt.Fprint(w, `{"secret":"bad\nGITHUB_TOKEN=TESTONLY"}`)
					default:
						fmt.Fprint(w, `{"gatewayId":"gw-enrolled","secret":"TESTONLY_secret","deliveryKey":"TESTONLY_delivery","tenant":"local"}`)
					}
				default:
					t.Error("unrecognized endpoint")
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			if mode == "nous" {
				if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"version":1,"providers":{"nous":{"access_token":"TESTONLY_identity","expires_at":"2099-01-01T00:00:00Z"}}}`), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv("GATEWAY_RELAY_IDP_TOKEN_URL", server.URL+"/idp")
			}
			if mode == "partial" || mode == "form" {
				t.Setenv("GATEWAY_RELAY_IDP_CLIENT_ID", "client")
			}
			if mode == "form" {
				t.Setenv("GATEWAY_RELAY_IDP_CLIENT_SECRET", "TESTONLY_form")
				t.Setenv("GATEWAY_RELAY_IDP_SCOPE", "relay")
			}
			path := filepath.Join(dir, ".env")
			if err := os.WriteFile(path, []byte("OTHER_SETTING=keep\n"), 0600); err != nil {
				t.Fatal(err)
			}
			ws := "ws" + strings.TrimPrefix(server.URL, "http") + "/relay"
			code, out, e := run("gateway", "enroll", "--gateway-id", "gw-local", "--token", "TESTONLY_once", "--connector-url", ws, "--wake-url", server.URL+"/wake")
			env := dotenv.ParseFile(path)
			if strings.Contains(out+e, "TESTONLY") || env["OTHER_SETTING"] != "keep" {
				t.Fatal("credential exposed or unrelated .env data lost")
			}
			if mode == "denied" || mode == "malformed" || mode == "partial" {
				if code != 1 || len(env) != 1 || mode == "partial" && enrolled.Load() != 0 {
					t.Fatalf("invalid request stored credentials or was not rejected: %d", code)
				}
				return
			}
			if code != 0 || enrolled.Load() != 1 || env["GATEWAY_RELAY_ID"] != "gw-enrolled" || env["GATEWAY_RELAY_URL"] != ws || env["GATEWAY_RELAY_SECRET"] != "TESTONLY_secret" || env["GATEWAY_RELAY_DELIVERY_KEY"] != "TESTONLY_delivery" || !strings.Contains(out, "GATEWAY_RELAY_SECRET=<hidden>") {
				t.Fatalf("wrong enrollment result %d (calls %d)", code, enrolled.Load())
			}
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0600 {
				t.Fatal("insecure relay storage")
			}
		})
	}
}
