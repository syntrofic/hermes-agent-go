package tuigateway

// Handshake and capability probes (official methods_voice / server inline readers).

func init() {
	Register("ping", func(c Conn, rid any, params map[string]any) any {
		if r := RejectExtra(rid, "ping", params); r != nil {
			return r
		}
		return okResp(rid, pingResult{Pong: true})
	})
	Register("gateway.capabilities", func(c Conn, rid any, params map[string]any) any {
		if r := RejectExtra(rid, "gateway.capabilities", params); r != nil {
			return r
		}
		return okResp(rid, gatewayCapabilitiesResult{PerSessionExclusiveSubmit: PerSessionExclusiveSubmit})
	})
	Register("client.capabilities", func(c Conn, rid any, params map[string]any) any {
		if r := RejectExtra(rid, "client.capabilities", params, "server_requests", "desktop_local", "client"); r != nil {
			return r
		}
		if c.transport != nil {
			serverReqMu.Lock()
			c.transport.serverRequests = truthy(params["server_requests"])
			serverReqMu.Unlock()
		}
		// desktop_local / client identity are ignored when the transport has no
		// auth_identity / client_identity (official hasattr guards).
		return okResp(rid, clientCapabilitiesResult{
			ServerRequests:        append([]string(nil), ServerRequests...),
			DeclinesNotShown:      true,
			CanonicalClarifyBatch: true,
			ClientActivity:        c.ClientActivity,
		})
	})
	Register("client.activity", func(c Conn, rid any, params map[string]any) any {
		if r := RejectExtra(rid, "client.activity", params, "sessions", "idle_seconds", "basis", "can_alert", "away"); r != nil {
			return r
		}
		// Official accepts the report and keeps nothing on a transport with no presence.
		return okResp(rid, map[string]any{})
	})
	// Official /api/ws reader answers gateway.ping inline; stdio has no such method.
	Register("gateway.ping", func(c Conn, rid any, params map[string]any) any {
		if !c.GatewayPing {
			return UnknownMethod(rid, "gateway.ping")
		}
		if r := RejectExtra(rid, "gateway.ping", params); r != nil {
			return r
		}
		return okResp(rid, map[string]any{"ok": true})
	})
}
