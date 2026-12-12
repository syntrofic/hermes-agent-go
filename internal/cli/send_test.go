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

func TestSendMatchOfficial(t *testing.T) {
	gatewayHome(t)
	old := sendEndpoints
	sendEndpoints = map[string]string{}
	t.Cleanup(func() { sendEndpoints = old })
	replayOracleHomeSuite(t, "send.json")
}

func TestSendLoopback(t *testing.T) {
	dir := gatewayHome(t)
	for k, v := range map[string]string{
		"TELEGRAM_BOT_TOKEN": "TESTONLY_telegram", "TELEGRAM_HOME_CHANNEL": "123:42",
		"DISCORD_BOT_TOKEN": "TESTONLY_discord", "SLACK_BOT_TOKEN": "TESTONLY_slack",
		"WHATSAPP_CLOUD_PHONE_NUMBER_ID": "123456789012345", "WHATSAPP_CLOUD_ACCESS_TOKEN": "TESTONLY_meta",
	} {
		t.Setenv(k, v)
	}
	if err := os.WriteFile(filepath.Join(dir, "channel_aliases.json"), []byte(`{"discord":{"123":"tasks"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "body")
	if err := os.WriteFile(file, []byte("\ufeff  hello\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var body map[string]any
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid envelope")
		}
		switch r.URL.Path {
		case "/botTESTONLY_telegram/sendMessage":
			if body["text"] != "subject\n\nhello\n" || body["chat_id"] != "123" || body["message_thread_id"] != float64(42) {
				t.Error("invalid Telegram body")
			}
			fmt.Fprint(w, `{"ok":true,"result":{"message_id":71}}`)
		case "/channels/123/messages":
			if r.Header.Get("Authorization") != "Bot TESTONLY_discord" || body["content"] != "hello" {
				t.Error("invalid Discord body")
			}
			fmt.Fprint(w, `{"id":"d1"}`)
		case "/conversations.open":
			if body["users"] != "U123456789" {
				t.Error("invalid Slack DM lookup")
			}
			fmt.Fprint(w, `{"ok":true,"channel":{"id":"D7654321"}}`)
		case "/chat.postMessage":
			if r.Header.Get("Authorization") != "Bearer TESTONLY_slack" || body["channel"] != "D7654321" {
				t.Error("invalid Slack DM")
			}
			fmt.Fprint(w, `{"ok":true,"ts":"73.123"}`)
		case "/123456789012345/messages":
			if r.Header.Get("Authorization") != "Bearer TESTONLY_meta" || body["to"] != "15550000000" {
				t.Error("invalid WhatsApp Cloud body")
			}
			fmt.Fprint(w, `{"messages":[{"id":"m1"}]}`)
		case "/channels/999/messages":
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":"TESTONLY_discord"}`)
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	old := sendEndpoints
	sendEndpoints = map[string]string{"telegram": srv.URL, "discord": srv.URL, "slack": srv.URL, "whatsapp_cloud": srv.URL}
	t.Cleanup(func() { sendEndpoints = old })
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--to", "telegram", "--subject", "subject", "--file", file}, 0, "Sent to telegram home channel"},
		{[]string{"--to", "discord:#tasks", "--json"}, 0, `"message_id": "d1"`},
		{[]string{"--to", "slack:U123456789", "hello", "--quiet"}, 0, ""},
		{[]string{"--to", "whatsapp_cloud:+15550000000", "hello"}, 0, "sent"},
		{[]string{"--to", "discord:999", "hello"}, 1, "HTTP 403"},
		{[]string{"--to", "discord:999", "MEDIA:" + file}, 1, "No message was sent"},
	} {
		rc, out, e := runWithStdin("hello", append([]string{"send"}, tc.args...)...)
		if rc != tc.code || !strings.Contains(out+e, tc.want) || strings.Contains(out+e, "TESTONLY") || tc.want == "" && out+e != "" {
			t.Fatalf("%s rc=%d", tc.args[1], rc)
		}
	}
	if requests.Load() != 6 {
		t.Fatalf("unexpected requests %d", requests.Load())
	}
}

func TestWhatsAppSetupLocal(t *testing.T) {
	dir := gatewayHome(t)
	for _, v := range []string{"MODE", "ALLOWED_USERS", "ENABLED", "CLOUD_PHONE_NUMBER_ID", "CLOUD_ACCESS_TOKEN", "CLOUD_APP_ID", "CLOUD_WABA_ID", "CLOUD_APP_SECRET", "CLOUD_VERIFY_TOKEN", "CLOUD_ALLOWED_USERS"} {
		t.Setenv("WHATSAPP_"+v, "")
	}
	old, prev := interactive, whatsappPair
	interactive = func(c *Ctx) bool { return true }
	t.Cleanup(func() { interactive = old; whatsappPair = prev })
	var paired bool
	whatsappPair = func(c *Ctx, path string) error {
		if strArg(c, "passkey_browser") != "/test-browser" {
			t.Error("missing passkey argument")
		}
		if !paired {
			return nil
		}
		return os.WriteFile(filepath.Join(path, "creds.json"), []byte(`{"me":{"id":"TESTONLY_identity"}}`), 0600)
	}
	for _, ok := range []bool{false, true} {
		paired = ok
		code, out, e := runWithStdin("1\n123\nn\n", "whatsapp", "--passkey-browser", "/test-browser")
		if (code == 0) != ok || (sendEnv("WHATSAPP_ENABLED") == "true") != ok || strings.Contains(out+e, "TESTONLY") {
			t.Fatalf("pair verdict %d, expected %t", code, ok)
		}
	}
	paired = false
	rc, _, _ := runWithStdin("n\ny\n", "whatsapp", "--passkey-browser", "/test-browser")
	if rc != 1 || !whatsappPaired(filepath.Join(dir, "whatsapp", "session")) {
		t.Fatal("interrupted re-pair removed existing credentials")
	}
	rawToken := "EAATESTONLY_" + strings.Repeat("q", 103)
	input := "\n123456789012345\ninvalid\n" + rawToken + "\n" + strings.Repeat("a", 32) + "\n\n\n123, 456\n"
	code, out, e := runWithStdin(input, "whatsapp-cloud")
	env := dotenv.ParseFile(filepath.Join(dir, ".env"))
	if code != 0 || env["WHATSAPP_CLOUD_ACCESS_TOKEN"] != rawToken || len(env["WHATSAPP_CLOUD_VERIFY_TOKEN"]) < 42 || env["WHATSAPP_CLOUD_ALLOWED_USERS"] != "123,456" || strings.Contains(out+e, "TESTONLY") || strings.Contains(out+e, env["WHATSAPP_CLOUD_VERIFY_TOKEN"]) {
		t.Fatal("invalid cloud wizard or credentials exposed")
	}
}
