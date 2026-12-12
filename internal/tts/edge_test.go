package tts_test

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/tts"
)

func TestEdgeRateFromSpeed(t *testing.T) {
	if got := tts.EdgeRateFromSpeed(1.0); got != "+0%" {
		t.Fatalf("%q", got)
	}
	if got := tts.EdgeRateFromSpeed(1.5); got != "+50%" {
		t.Fatalf("%q", got)
	}
	if got := tts.EdgeRateFromSpeed(0.5); got != "-50%" {
		t.Fatalf("%q", got)
	}
}

func TestSynthesizeEdgeMockWS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Log(err)
			return
		}
		defer c.Close(websocket.StatusNormalClosure, "")
		ctx := r.Context()
		// drain config + ssml
		_, _, _ = c.Read(ctx)
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		if !strings.Contains(string(data), "Path:ssml") || !strings.Contains(string(data), "en-US-AriaNeural") {
			t.Errorf("ssml frame=%q", data)
		}
		// binary audio frame: uint16 header len + Path:audio\r\n\r\n + payload
		hdr := []byte("Path:audio\r\n\r\n")
		frame := make([]byte, 2+len(hdr)+4)
		binary.BigEndian.PutUint16(frame, uint16(len(hdr)))
		copy(frame[2:], hdr)
		copy(frame[2+len(hdr):], []byte("FAKE"))
		_ = c.Write(ctx, websocket.MessageBinary, frame)
		_ = c.Write(ctx, websocket.MessageText, []byte("Path:turn.end\r\n\r\n"))
	}))
	t.Cleanup(srv.Close)
	wss := "ws" + strings.TrimPrefix(srv.URL, "http")
	out := filepath.Join(t.TempDir(), "out.mp3")
	path, err := tts.SynthesizeEdge(context.Background(), "hello edge", out, tts.EdgeOpts{WSSURL: wss})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "FAKE" {
		t.Fatalf("%q", raw)
	}
}
