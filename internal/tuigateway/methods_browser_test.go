package tuigateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/browser"
)

func TestBrowserManageProfileScopedLiveEndpoint(t *testing.T) {
	browser.DefaultManager = browser.NewManager()
	t.Cleanup(func() { browser.DefaultManager = browser.NewManager() })
	first, second := t.TempDir(), t.TempDir()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/json/version" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"webSocketDebuggerUrl": "ws" + strings.TrimPrefix(serverURL(r), "http") + "/devtools/browser/token"})
	}))
	defer server.Close()
	endpoint := server.URL
	authority := &Authority{Profile: first}
	conn := Conn{Authority: authority}
	response := browserManage(conn, 1, map[string]any{"action": "connect", "url": endpoint})
	// The helper returns a JSON-RPC envelope. Inspect it through the same path
	// clients use rather than relying on its concrete map representation.
	encoded, _ := json.Marshal(response)
	var frame struct {
		Result map[string]any `json:"result"`
		Error  any            `json:"error"`
	}
	if json.Unmarshal(encoded, &frame) != nil || frame.Error != nil || frame.Result["connected"] != true {
		t.Fatalf("connect %s", encoded)
	}
	if requests.Load() != 1 || browser.DefaultManager.Raw(first) != endpoint || browser.DefaultManager.Raw(second) != "" {
		t.Fatalf("endpoint leaked or not probed: requests=%d first=%q second=%q", requests.Load(), browser.DefaultManager.Raw(first), browser.DefaultManager.Raw(second))
	}
	response = browserManage(Conn{Authority: &Authority{Profile: second}}, 2, map[string]any{"action": "status"})
	encoded, _ = json.Marshal(response)
	if json.Unmarshal(encoded, &frame) != nil || frame.Result["connected"] != false {
		t.Fatalf("second profile status %s", encoded)
	}
	response = browserManage(conn, 3, map[string]any{"action": "disconnect"})
	encoded, _ = json.Marshal(response)
	if json.Unmarshal(encoded, &frame) != nil || frame.Result["connected"] != false || browser.DefaultManager.Raw(first) != "" {
		t.Fatalf("disconnect %s", encoded)
	}
}

func serverURL(r *http.Request) string {
	return "http://" + r.Host
}
