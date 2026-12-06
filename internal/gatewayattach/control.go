package gatewayattach

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"time"
)

func connectPrivate(home string, timeout time.Duration) (net.Conn, error) {
	path, err := resolvePrivateSocketPath(home)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: timeout}
	conn, err := d.Dial("unix", path)
	if err != nil {
		return nil, err
	}
	if uid, ok := peerUID(conn); ok && uid != os.Getuid() {
		conn.Close()
		return nil, discoveryErr("unsafe_control_peer")
	}
	return conn, nil
}

func peerUID(conn net.Conn) (int, bool) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, false
	}
	var uid int
	var okk bool
	_ = raw.Control(func(fd uintptr) {
		u, _, err := getPeerCred(int(fd))
		if err == nil {
			uid, okk = u, true
		}
	})
	return uid, okk
}

func readLineLimited(conn net.Conn, deadline time.Time, max int) ([]byte, error) {
	var data []byte
	buf := make([]byte, 4096)
	for {
		if !deadline.IsZero() {
			_ = conn.SetReadDeadline(deadline)
		}
		n, err := conn.Read(buf)
		if n > 0 {
			data = append(data, buf[:n]...)
			if len(data) > max {
				return nil, discoveryErr("oversized_control_response")
			}
			for i, b := range data {
				if b == '\n' {
					return data[:i+1], nil
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				if len(data) == 0 {
					return nil, discoveryErr("incomplete_control_response")
				}
				return nil, discoveryErr("incomplete_control_response")
			}
			return nil, err
		}
	}
}

func queryIdentify(home string, timeout time.Duration) (map[string]any, error) {
	deadline := time.Now().Add(timeout)
	req := []byte(`{"protocol":1,"verb":"identify","id":1}` + "\n")
	conn, err := connectPrivate(home, timeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	budget := time.Until(deadline)
	if budget <= 0 {
		return nil, errTimeout()
	}
	_ = conn.SetDeadline(deadline)
	if _, err := conn.Write(req); err != nil {
		return nil, err
	}
	raw, err := readLineLimited(conn, deadline, 524288)
	if err != nil {
		return nil, err
	}
	return identifyResponse(raw)
}

func privateControlQuery(home string, request []byte, timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	conn, err := connectPrivate(home, timeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if _, err := conn.Write(request); err != nil {
		return nil, clientErr("Gateway bootstrap timed out")
	}
	raw, err := readLineLimited(conn, deadline, 65536)
	if err != nil {
		if _, ok := err.(*DiscoveryError); ok {
			return nil, clientErr("Invalid gateway bootstrap response")
		}
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			return nil, clientErr("Gateway bootstrap timed out")
		}
		return nil, clientErr("Invalid gateway bootstrap response")
	}
	return raw, nil
}

func identifyResponse(data []byte) (map[string]any, error) {
	line := data
	for i, b := range data {
		if b == '\n' {
			line = data[:i]
			break
		}
	}
	var response map[string]any
	if err := json.Unmarshal(line, &response); err != nil {
		return nil, discoveryErr("invalid_control_response")
	}
	ok, _ := response["ok"].(bool)
	prot, _ := asInt(response["protocol"])
	id, idOK := asInt(response["id"])
	result, resultOK := response["result"].(map[string]any)
	if !ok || !idOK || prot != 1 || id != 1 || !resultOK {
		return nil, discoveryErr("invalid_control_response")
	}
	return result, nil
}

func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if x == float64(int(x)) {
			return int(x), true
		}
	case int:
		return x, true
	case int64:
		return int(x), true
	case json.Number:
		i, err := x.Int64()
		return int(i), err == nil
	}
	return 0, false
}

func errTimeout() error { return os.ErrDeadlineExceeded }
