package tools

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestTextToSpeechEdgeLive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.Close(websocket.StatusNormalClosure, "")
		ctx := r.Context()
		_, _, _ = c.Read(ctx)
		_, _, _ = c.Read(ctx)
		hdr := []byte("Path:audio\r\n\r\n")
		frame := make([]byte, 2+len(hdr)+3)
		binary.BigEndian.PutUint16(frame, uint16(len(hdr)))
		copy(frame[2:], hdr)
		copy(frame[2+len(hdr):], []byte("EDG"))
		_ = c.Write(ctx, websocket.MessageBinary, frame)
		_ = c.Write(ctx, websocket.MessageText, []byte("Path:turn.end\r\n\r\n"))
	}))
	t.Cleanup(srv.Close)
	prevP, prevW := ttsProviderOverride, ttsEdgeWSSURL
	t.Cleanup(func() { ttsProviderOverride, ttsEdgeWSSURL = prevP, prevW })
	ttsProviderOverride = "edge"
	ttsEdgeWSSURL = "ws" + strings.TrimPrefix(srv.URL, "http")
	dir := t.TempDir()
	out := filepath.Join(dir, "edge.mp3")
	raw := TextToSpeech(map[string]any{"text": "hi", "output_path": out}, Env{Home: dir, HermesHome: dir})
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m["success"] != true || m["provider"] != "edge" {
		t.Fatalf("%v", m)
	}
	b, _ := os.ReadFile(out)
	if string(b) != "EDG" {
		t.Fatalf("%q", b)
	}
}
