package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPeerMatchOfficial(t *testing.T) {
	for _, name := range []string{"sample", "hello-test", "beta"} {
		t.Setenv(peerKeyEnv(name), "")
	}
	replayOracleHomeSuite(t, "peer.json")
}

func TestPeerLoopbackBotChat(t *testing.T) {
	oneshotHome(t)
	t.Setenv(peerKeyEnv("box"), "")
	t.Setenv("HERMES_TURN_AUTHOR", `{"id":"bot:a","origin":"test","is_bot":"yes","hops":3,"other":"untrusted"}`)
	var created, dm atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer TESTONLY_peer" || r.Header.Get("User-Agent") != "hermes-peer-dm" {
			t.Error("bad auth/user agent")
		}
		var body map[string]any
		if r.Method == "POST" {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
		}
		switch r.Method + " " + r.URL.EscapedPath() {
		case "GET /p/research/api/sessions":
			if r.URL.Query().Get("include_hidden") != "1" || r.URL.Query().Get("title") != "Bot Chat" {
				t.Error("missed hidden canonical session")
			}
			if created.Load() == 0 {
				fmt.Fprint(w, `{"data":[]}`)
			} else {
				fmt.Fprint(w, `{"data":[{"title":"other","id":"other"},{"id":"s/1","title":"Bot Chat"}]}`)
			}
		case "POST /p/research/api/sessions":
			if body["title"] != "Bot Chat" || body["source"] != "bot_peer_dm" || created.Add(1) != 1 {
				t.Error("unexpected session creation")
			}
			fmt.Fprint(w, `{"session":{"id":"s/1"}}`)
		case "POST /p/research/api/sessions/s%2F1/chat":
			author, _ := body["author"].(map[string]any)
			if body["message"] != "hello" || author["id"] != "bot:test/a" || author["is_bot"] != true || author["other"] != nil {
				t.Error("unexpected turn")
			}
			switch dm.Add(1) {
			case 1:
				fmt.Fprint(w, `{"message":{"content":"answer\n\nNO_REPLY"}}`)
			case 2:
				fmt.Fprint(w, `{"object":"hermes.session.chat.queued","delivery_id":"d-1"}`)
			default:
				fmt.Fprint(w, `{"message":{"content":"[SILENT]"}}`)
			}
		case "GET /p/research/v1/capabilities":
			fmt.Fprint(w, `{"features":{"runs_idempotency":{"supported":true,"durable":true}}}`)
		case "POST /p/research/v1/runs":
			if r.Header.Get("Idempotency-Key") != "request-1" || body["input"] != "hello" || body["session_id"] != "s/1" {
				t.Error("wrong async request")
			}
			fmt.Fprint(w, `{"run_id":"run-1","replayed":true}`)
		case "GET /p/research/v1/runs/run-1":
			fmt.Fprint(w, `{"status":"completed","output":"done\u001b TESTONLY_peer"}`)
		case "POST /p/research/v1/runs/run-1/stop":
			fmt.Fprint(w, `{"status":"stopped"}`)
		case "GET /p/hermes/health":
			w.WriteHeader(404)
			fmt.Fprint(w, `{"code":"profile_unknown"}`)
		default:
			t.Errorf("unexpected request path %q", r.URL.EscapedPath())
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"add", "box", "--url", server.URL, "--key", "TESTONLY_peer"}, 0, "key stored"},
		{[]string{"dm", "box/Research"}, 0, "answer\n"},
		{[]string{"dm", "box/research", "hello", "--json"}, 0, `"delivery_id": "d-1"`},
		{[]string{"dm", "box/research", "hello"}, 0, "(no reply)"},
		{[]string{"run", "box/research", "hello", "--idempotency-key", "request-1"}, 0, "run-1: started (replayed)"},
		{[]string{"status", "box/research", "run-1"}, 0, "done <redacted>"},
		{[]string{"stop", "box/research", "run-1", "--json"}, 0, `"status": "stopped"`},
		{[]string{"dm", "box/hermes", "hello"}, 1, "box/default"},
	} {
		code, out, e := runWithStdin(" hello\n", append([]string{"peer"}, tc.args...)...)
		if code != tc.code || !strings.Contains(out+e, tc.want) || strings.Contains(out+e, "TESTONLY") || strings.ContainsAny(out+e, "\x1b") {
			t.Fatalf("unexpected peer %s verdict code=%d", tc.args[0], code)
		}
	}
	if created.Load() != 1 || dm.Load() != 3 {
		t.Fatal("replayed chat or created duplicate session")
	}
}

func TestPeerRejectsRedirect(t *testing.T) {
	oneshotHome(t)
	t.Setenv(peerKeyEnv("box"), "")
	var stolen atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { stolen.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	if code, _, _ := run("peer", "add", "box", "--url", srv.URL, "--key", "TESTONLY_redirect"); code != 0 {
		t.Fatal("could not save peer")
	}
	code, out, e := run("peer", "status", "box", "123")
	if code != 1 || stolen.Load() != 0 || strings.Contains(out+e, "TESTONLY") {
		t.Fatal("cross-origin redirect accepted or key leaked")
	}
}
