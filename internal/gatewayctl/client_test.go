package gatewayctl

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestQueryNoSocket(t *testing.T) {
	if r := Query(t.TempDir(), "reload-plugins", nil, time.Second); r != nil {
		t.Fatalf("got %v", r)
	}
}

func TestQueryRoundTrip(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "gwc")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	ln, err := net.Listen("unix", filepath.Join(dir, "gateway.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan map[string]any, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		line, _ := bufio.NewReader(c).ReadBytes('\n')
		var req map[string]any
		json.Unmarshal(line, &req)
		got <- req
		c.Write([]byte(`{"ok": true, "id": 1, "result": {"reloaded": true}}` + "\n"))
	}()
	r := Query(dir, "reload-plugins", map[string]any{"home": dir}, 2*time.Second)
	if r == nil || r["reloaded"] != true {
		t.Fatalf("result %v", r)
	}
	req := <-got
	if req["verb"] != "reload-plugins" || req["protocol"] != float64(1) {
		t.Fatalf("request %v", req)
	}
}
