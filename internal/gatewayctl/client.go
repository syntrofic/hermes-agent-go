// Package gatewayctl is the client side of official gateway/control_socket.py: one JSON line in,
// one JSON line out over the per-home AF_UNIX socket. Any failure returns nil, as official
// query_gateway_control does, so callers fall back to their "no gateway answered" text.
package gatewayctl

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ProtocolVersion is official CONTROL_PROTOCOL_VERSION.
const ProtocolVersion = 1

const maxResponseBytes = 512 * 1024

// SocketPath is official resolve_client_socket_path (POSIX): home/gateway.sock when it exists,
// else the target named by home/gateway.sock.path when that exists; "" otherwise. Path discovery
// only (the private-socket pointer validation for an unprivate direct socket is not ported: the
// direct path is returned, which official also does when no valid pointer exists).
func SocketPath(home string) string {
	direct := filepath.Join(home, "gateway.sock")
	if _, err := os.Lstat(direct); err == nil {
		return direct
	}
	if b, err := os.ReadFile(filepath.Join(home, "gateway.sock.path")); err == nil {
		t := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
		if t != "" {
			if _, err := os.Stat(t); err == nil {
				return t
			}
		}
	}
	return ""
}

// Query is official query_gateway_control: the result payload of an ok answer, else nil.
func Query(home, verb string, params map[string]any, timeout time.Duration) map[string]any {
	path := SocketPath(home)
	if path == "" {
		return nil
	}
	payload := map[string]any{"verb": verb, "id": 1, "protocol": ProtocolVersion}
	if len(params) > 0 {
		payload["params"] = params
	}
	req, _ := json.Marshal(payload)
	conn, err := net.DialTimeout("unix", path, timeout)
	if err != nil {
		return nil
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return nil
	}
	line, err := bufio.NewReaderSize(&limited{conn, maxResponseBytes + 1}, 65536).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil
	}
	var resp map[string]any
	if json.Unmarshal([]byte(strings.TrimRight(string(line), "\n")), &resp) != nil {
		return nil
	}
	if ok, _ := resp["ok"].(bool); !ok {
		return nil
	}
	res, _ := resp["result"].(map[string]any)
	return res
}

type limited struct {
	c net.Conn
	n int
}

func (l *limited) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, os.ErrDeadlineExceeded
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	k, err := l.c.Read(p)
	l.n -= k
	return k, err
}
