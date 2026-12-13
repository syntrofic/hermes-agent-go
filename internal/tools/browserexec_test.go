package tools

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestHarnessEndpointNameMatchesDaemonIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"default shared", map[string]string{"BH_RUNTIME_DIR": "/runtime", "BH_RUNTIME_DIR_SHARED": "1"}, "bu-default.sock"},
		{"named shared", map[string]string{"BH_RUNTIME_DIR": "/runtime", "BH_RUNTIME_DIR_SHARED": "1", "BU_NAME": "review"}, "bu-review.sock"},
		{"isolated explicit", map[string]string{"BH_RUNTIME_DIR": "/runtime", "BH_RUNTIME_DIR_SHARED": "0", "BU_NAME": "review"}, "bu.sock"},
		{"runtime implies shared", map[string]string{"BH_RUNTIME_DIR": "/runtime", "BU_NAME": "review"}, "bu-review.port"},
		{"tmp fallback", map[string]string{"BH_TMP_DIR": "/tmp", "BH_RUNTIME_DIR_SHARED": "1", "BU_NAME": "review"}, "bu-review.sock"},
		{"default unscoped", map[string]string{}, "bu.sock"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			suffix := ".sock"
			if strings.HasSuffix(tc.want, ".port") {
				suffix = ".port"
			}
			if got := harnessEndpointName(tc.env, suffix); got != tc.want {
				t.Fatalf("endpoint = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHarnessCurrentTargetUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket")
	}
	dir, err := os.MkdirTemp("/tmp", "bhct-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	env := map[string]string{"BH_RUNTIME_DIR": dir, "BH_RUNTIME_DIR_SHARED": "1", "BU_NAME": "s1"}
	path := filepath.Join(dir, "bu-s1.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	requests := make(chan map[string]any, 1)
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		var request map[string]any
		if err := json.NewDecoder(conn).Decode(&request); err != nil {
			serverErr <- err
			return
		}
		requests <- request
		_, err = fmt.Fprint(conn, "{\"targetId\":\"T-own\",\"url\":\"https://accounts.example/login\"}\n")
		serverErr <- err
	}()
	if got := harnessCurrentTarget(env); got != "T-own" {
		t.Fatalf("target = %q", got)
	}
	select {
	case request := <-requests:
		if !reflect.DeepEqual(request, map[string]any{"meta": "current_tab"}) {
			t.Fatalf("request = %#v", request)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not receive current_tab")
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
	if got := harnessCurrentTarget(map[string]string{"BH_RUNTIME_DIR": dir, "BH_RUNTIME_DIR_SHARED": "1", "BU_NAME": "missing"}); got != "" {
		t.Fatalf("missing daemon target = %q", got)
	}
}

func TestHarnessCurrentTargetWindowsPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	port := listener.Addr().(*net.TCPAddr).Port
	dir := t.TempDir()
	env := map[string]string{"BH_RUNTIME_DIR": dir, "BH_RUNTIME_DIR_SHARED": "1", "BU_NAME": "s1"}
	if err := os.WriteFile(filepath.Join(dir, "bu-s1.port"), []byte("\ufeff{\"port\":"+fmt.Sprint(port)+",\"token\":\"secret-token\"}"), 0600); err != nil {
		t.Fatal(err)
	}
	requests := make(chan map[string]any, 1)
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		var request map[string]any
		if err := json.NewDecoder(conn).Decode(&request); err != nil {
			serverErr <- err
			return
		}
		requests <- request
		_, err = fmt.Fprint(conn, "{\"targetId\":\"T-windows\"}\n")
		serverErr <- err
	}()
	if got := harnessCurrentTargetOn("windows", env, 2*time.Second); got != "T-windows" {
		t.Fatalf("target = %q", got)
	}
	select {
	case request := <-requests:
		if !reflect.DeepEqual(request, map[string]any{"meta": "current_tab", "token": "secret-token"}) {
			t.Fatalf("request = %#v", request)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not receive authenticated current_tab")
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestHarnessCurrentTargetRejectsInvalidEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record string
	}{
		{"malformed", "not json"},
		{"missing port", `{"token":"x"}`},
		{"non numeric port", `{"port":"no"}`},
		{"out of range port", `{"port":70000}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "bu-default.port"), []byte(tc.record), 0600); err != nil {
				t.Fatal(err)
			}
			env := map[string]string{"BH_RUNTIME_DIR": dir, "BH_RUNTIME_DIR_SHARED": "1"}
			if got := harnessCurrentTargetOn("windows", env, 100*time.Millisecond); got != "" {
				t.Fatalf("invalid endpoint target = %q", got)
			}
		})
	}
}

func TestHarnessExchangeRejectsNonStringTargetAndOversizedReply(t *testing.T) {
	for _, reply := range []string{
		"{\"targetId\":42}\n",
		"{\"targetId\":\"\"}\n",
		"{\"targetId\":null}\n",
		"not json\n",
		strings.Repeat("x", (1<<16)+1),
	} {
		client, server := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer server.Close()
			var request map[string]any
			if json.NewDecoder(server).Decode(&request) != nil {
				return
			}
			_, _ = fmt.Fprint(server, reply)
		}()
		if got := harnessExchangeCurrentTarget(client, map[string]any{"meta": "current_tab"}, time.Second); got != "" {
			t.Fatalf("reply %q produced target %q", reply, got)
		}
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("reply server blocked")
		}
	}
}
