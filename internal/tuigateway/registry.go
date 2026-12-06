package tuigateway

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Handler answers one admitted JSON-RPC request. rid is the request id as
// received; params is never nil. The return value is the response frame
// (OK/Err), or nil when the handler writes its own response later.
//
// This is the Go counterpart of official tui_gateway.server.register_method:
// one name → one handler. Every method family registers its handlers from its
// own file in init(), so lanes never edit a shared switch.
type Handler func(c Conn, rid any, params map[string]any) any

var (
	registryMu sync.RWMutex
	registry   = map[string]Handler{}
)

// Register installs h for method. Registering a name twice panics: it means two
// files claim the same wire method.
func Register(method string, h Handler) {
	if method == "" || h == nil {
		panic("tuigateway.Register: empty method or nil handler")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := registry[method]; dup {
		panic(fmt.Sprintf("tuigateway.Register: %q registered twice", method))
	}
	registry[method] = h
}

// Lookup returns the handler registered for method.
func Lookup(method string) (Handler, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	h, ok := registry[method]
	return h, ok
}

// Methods lists every registered method name, sorted.
func Methods() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]string, 0, len(registry))
	for k := range registry {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// OK is official server._ok.
func OK(rid any, result any) any { return okResp(rid, result) }

// Err is official server._err without data.
func Err(rid any, code int, msg string) any { return errResp(rid, code, msg) }

// ErrData is official server._err with a data member.
func ErrData(rid any, code int, msg string, data any) any {
	return rpcResponse{JSONRPC: "2.0", ID: rid, Error: &rpcError{Code: code, Message: msg, Data: data}}
}

// UnknownMethod is the official -32601 frame for a name with no handler.
func UnknownMethod(rid any, method string) any {
	return errResp(rid, -32601, unknownMethodMessage(method))
}

// RejectExtra returns the official 4000 invalid-params frame for the first
// params key not in allowed (pydantic extra="forbid"), or nil.
func RejectExtra(rid any, method string, params map[string]any, allowed ...string) any {
	set := make(map[string]struct{}, len(allowed))
	for _, a := range allowed {
		set[a] = struct{}{}
	}
	for key := range params {
		if _, ok := set[key]; !ok {
			return errResp(rid, 4000, invalidParamsMessage(method, key, "Extra inputs are not permitted"))
		}
	}
	return nil
}

// InvalidParams is the official 4000 frame for one pydantic error location.
func InvalidParams(rid any, method, loc, msg string) any {
	return errResp(rid, 4000, invalidParamsMessage(method, loc, msg))
}

// HandlerError is the official -32000 frame entry.py / rpc_dispatch.py send
// when a handler raises: "handler error: <str(exc)>".
func HandlerError(rid any, exc string) any {
	return errResp(rid, -32000, "handler error: "+exc)
}

// PyTypeName is Python type(v).__name__ for a value json.loads produced
// (HandleLine decodes numbers as json.Number to keep int vs float).
func HandlerError(rid any, exc string) any { return errResp(rid, -32000, "handler error: "+exc) }
func PyTypeName(v any) string {
	switch x := v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case []any:
		return "list"
	case map[string]any:
		return "dict"
	case json.Number:
		if strings.ContainsAny(string(x), ".eE") {
			return "float"
		}
		return "int"
	case float64:
		if x == float64(int64(x)) {
			return "int"
		}
		return "float"
	case int, int64:
		return "int"
	}
	return fmt.Sprintf("%T", v)
}

// PyTruthy is Python bool(v) for a json.loads value.
func PyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case float64:
		return x != 0
	}
	return true
}
