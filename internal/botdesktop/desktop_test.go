package botdesktop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func isolated(t *testing.T) Desktop {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("HERMES_HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("TERMINAL_ENV", "")
	return New(dir)
}

func TestDisplayStatusOracle(t *testing.T) {
	d := isolated(t)
	raw, err := os.ReadFile("../../testdata/golden/oracle/display.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]any
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	compare := func(name string, row map[string]any) {
		t.Helper()
		delete(row, "profile_key")
		delete(row, "since")
		if l, ok := row["lease"].(map[string]any); ok {
			delete(l, "since")
		}
		data, e := json.Marshal(row)
		if e != nil {
			t.Fatal(e)
		}
		var got map[string]any
		if e = json.Unmarshal(data, &got); e != nil {
			t.Fatal(e)
		}
		if !reflect.DeepEqual(got, fixture[name]) {
			t.Fatalf("%s: got %v want %v", name, got, fixture[name])
		}
	}
	compare("unsupported", d.snapshot(false))
	l, changed, err := d.Transition("testonly-viewer", "fixture", true, false)
	if err != nil || !changed {
		t.Fatal(err)
	}
	compare("holder", l.Public())
	if thumb := d.Thumbnail(context.Background()); thumb["data_url"] != nil || thumb["suppressed"] != "human_has_control" {
		t.Fatal("human screen exposed")
	}
	if _, changed, e := d.Transition("testonly-viewer", "changed", true, false); changed || e != nil {
		t.Fatal("idempotent acquire changed lease")
	}
	if _, changed, e := d.Transition("other-viewer", "", false, false); changed || e != nil {
		t.Fatal("stale viewer could release")
	}
	if _, changed, e := d.Transition("", "", false, false); changed || e != nil {
		t.Fatal("bare release stole lease")
	}
	if _, e := d.Stop(false); e != HumanControl {
		t.Fatal("unforced stop bypassed takeover", e)
	}
	l, changed, err = d.Transition("testonly-viewer", "", false, false)
	if err != nil || !changed {
		t.Fatal(err)
	}
	compare("returned", l.Public())
	if st, err := os.Stat(d.file("lease.json")); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("unsafe lease permissions")
	}
}

func TestDisplayPrivateStateAndSandbox(t *testing.T) {
	d := isolated(t)
	if err := d.ensure(); err != nil {
		t.Fatal(err)
	}
	if err := d.write("lease.json", []byte("bad")); err != nil {
		t.Fatal(err)
	}
	if d.Lease().Holder != Human {
		t.Fatal("corrupt lease opened input")
	}
	if err := os.Remove(d.file("lease.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(d.Home, "config.yaml"), d.file("lease.json")); err != nil {
		t.Fatal(err)
	}
	if d.Lease().Holder != Human {
		t.Fatal("symlink opened input")
	}
	if err := d.write("launcher.pid", []byte("1 0 untrusted")); err != nil {
		t.Fatal(err)
	}
	if d.Socket() != "" || d.PublishedDisplay() != "" {
		t.Fatal("unverified launcher trusted")
	}
	if err := os.WriteFile(filepath.Join(d.Home, "config.yaml"), []byte("terminal:\n  backend: docker\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Fatal("sandbox silently used host", err)
	}
	t.Setenv("TERMINAL_DOCKER_IMAGE", "")
	t.Setenv("TERMINAL_DOCKER_IMAGE_PINNED", "")
	script := "#!/bin/sh\nprintf 'test\\timage-a\\nalt\\timage-b\\ntwo\\timage-a\\n'\n"
	if err := os.WriteFile(filepath.Join(d.Home, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	chosen, err := d.SwitchSandboxImage(context.Background(), false)
	if err != nil || chosen != "image-a" {
		t.Fatalf("unexpected image: %q %v", chosen, err)
	}
	if _, e := d.SwitchSandboxImage(context.Background(), true); e != noSwitch {
		t.Fatal("switched explicit pin")
	}
}

func TestDisplayRFBLeaseFilter(t *testing.T) {
	allowed := false
	filter := NewFilter(func() bool { return allowed })
	header := []byte("RFB 003.008\n\x01\x00")
	for i, b := range header {
		data, err := filter.Feed([]byte{b})
		if i == 13 {
			b = 1
		}
		if err != nil || !bytes.Equal(data, []byte{b}) {
			t.Fatal("handshake changed", i)
		}
	}
	read := []byte{3, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	key := []byte{4, 1, 0, 0, 0, 0, 0, 65}
	paste := []byte{6, 0, 0, 0, 255, 255, 255, 254, 'A', 'B'}
	out, err := filter.Feed(bytes.Join([][]byte{key, paste, read, key}, nil))
	if err != nil || !bytes.Equal(out, read) {
		t.Fatal("watcher injected input")
	}
	allowed = true
	for _, b := range [][]byte{key, paste} {
		out, err = filter.Feed(b[:5])
		if err != nil || len(out) > 0 {
			t.Fatal("partial input leaked")
		}
		out, err = filter.Feed(b[5:])
		if err != nil || !bytes.Equal(out, b) {
			t.Fatal("bad fragmented input")
		}
	}
	if _, err := filter.Feed([]byte{6, 0, 0, 0, 127, 255, 255, 255}); err == nil {
		t.Fatal("accepted unbounded clipboard")
	}
	if _, err := NewFilter(func() bool { return true }).Feed([]byte("RFB 003.003\n")); err == nil {
		t.Fatal("invalid handshake framing")
	}
}

func TestDisplayBridgeLocalOnly(t *testing.T) {
	d := isolated(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := httptest.NewUnstartedServer(nil)
	addr := server.Listener.Addr().String()
	origin := "http://" + addr
	b := NewBridge(d.Home, addr, origin)
	var requests sync.WaitGroup
	requests.Add(3)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer requests.Done()
		b.ServeHTTP(w, r)
	})
	source, sink := net.Pipe()
	defer sink.Close()
	b.connect = func(context.Context) (net.Conn, error) { return source, nil }
	server.Start()
	defer server.Close()
	defer b.Revoke()
	grant := b.Admit(ctx)
	viewer := "fixture"
	token, err := Issue(grant, d, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Issue(grant, New(t.TempDir()), viewer); err == nil {
		t.Fatal("minted for another profile")
	}
	target := "ws://" + addr + "/api/display/ws?display_ticket=" + token
	opt := &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://other.invalid"}}}
	if ws, resp, e := websocket.Dial(ctx, target, opt); e == nil || resp == nil || resp.StatusCode != 403 {
		if ws != nil {
			ws.CloseNow()
		}
		t.Fatal("foreign Origin admitted")
	}
	opt.HTTPHeader.Set("Origin", origin)
	ws, _, err := websocket.Dial(ctx, target, opt)
	if err != nil {
		t.Fatal("private upgrade failed")
	}
	defer ws.CloseNow()
	if second, resp, e := websocket.Dial(ctx, target, opt); e == nil || resp == nil || resp.StatusCode != 401 {
		if second != nil {
			second.CloseNow()
		}
		t.Fatal("ticket replay")
	}
	_ = sink.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err = sink.Write([]byte("screen-frame")); err != nil {
		t.Fatal(err)
	}
	kind, body, err := ws.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || string(body) != "screen-frame" {
		t.Fatal("display stream", err)
	}
	wire := []byte("RFB 003.008\n\x01\x00")
	if err := ws.Write(ctx, websocket.MessageBinary, wire); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(wire))
	if _, err := io.ReadFull(sink, got); err != nil || got[13] != 1 {
		t.Fatal("unshared viewer", err)
	}
	if n := b.Revoke(); n != 1 {
		t.Fatalf("revoked %d sockets", n)
	}
	if _, err := Issue(grant, d, viewer); err == nil {
		t.Fatal("expired browser minted another ticket")
	}
	if _, _, err = ws.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatal("display socket stayed open")
	}
	handled := make(chan struct{})
	go func() {
		requests.Wait()
		close(handled)
	}()
	select {
	case <-handled:
	case <-time.After(5 * time.Second):
		t.Fatal("display handlers did not finish")
	}
}
