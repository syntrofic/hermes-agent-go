package tuigateway

import (
	"encoding/json"
	"testing"
)

func TestRegistryRoutesHandshakeMethods(t *testing.T) {
	want := []string{"client.activity", "client.capabilities", "gateway.capabilities", "gateway.ping", "ping"}
	got := map[string]bool{}
	for _, m := range Methods() {
		got[m] = true
	}
	for _, m := range want {
		if !got[m] {
			t.Fatalf("method %q not registered; have %v", m, Methods())
		}
	}
}

func TestRegisterTwicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic on duplicate Register")
		}
	}()
	Register("ping", func(Conn, any, map[string]any) any { return nil })
}

func TestRegisteredHandlerAndErrData(t *testing.T) {
	Register("test.registry.echo", func(c Conn, rid any, params map[string]any) any {
		if r := RejectExtra(rid, "test.registry.echo", params, "x"); r != nil {
			return r
		}
		if params["x"] == "bad" {
			return ErrData(rid, 4001, "bad x", map[string]any{"field": "x"})
		}
		return OK(rid, params)
	})
	cases := []struct{ in, want string }{
		{`{"jsonrpc":"2.0","id":1,"method":"test.registry.echo","params":{"x":1}}`, `{"jsonrpc":"2.0","id":1,"result":{"x":1}}`},
		{`{"jsonrpc":"2.0","id":2,"method":"test.registry.echo","params":{"y":1}}`, `{"jsonrpc":"2.0","id":2,"error":{"code":4000,"message":"invalid params for test.registry.echo: y: Extra inputs are not permitted — the client and the Hermes backend are out of sync (different versions); run ` + "`hermes update`" + ` and restart both"}}`},
		{`{"jsonrpc":"2.0","id":3,"method":"test.registry.echo","params":{"x":"bad"}}`, `{"jsonrpc":"2.0","id":3,"error":{"code":4001,"message":"bad x","data":{"field":"x"}}}`},
		{`{"jsonrpc":"2.0","id":4,"method":"test.registry.missing"}`, `{"jsonrpc":"2.0","id":4,"error":{"code":-32601,"message":"unknown method: test.registry.missing — not available on this Hermes backend"}}`},
	}
	for _, tc := range cases {
		b, _ := json.Marshal(HandleLine(tc.in))
		if string(b) != tc.want {
			t.Fatalf("in %s\n got %s\nwant %s", tc.in, b, tc.want)
		}
	}
}
