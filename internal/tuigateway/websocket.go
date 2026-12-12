package tuigateway

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// ServeWebSocket uses the same JSON-RPC dispatcher on authenticated local
// gateway connections and on the dashboard's authenticated /api/ws route.
func (session Conn) ServeWebSocket(ctx context.Context, conn *websocket.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer session.bindTransport(ctx, func(v any) error {
		deadline, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		return writeWSJSON(deadline, conn, v)
	})()
	conn.SetReadLimit(4 << 20)
	if err := writeWSJSON(ctx, conn, session.ReadyNotification()); err != nil {
		return
	}
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		line := strings.TrimSpace(string(data))
		if line == "" {
			continue
		}
		if err := session.respond(line); err != nil {
			return
		}
	}
}

func writeWSJSON(ctx context.Context, conn *websocket.Conn, obj any) error {
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, b)
}
