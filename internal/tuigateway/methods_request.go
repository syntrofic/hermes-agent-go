package tuigateway

import "fmt"

// Official methods_prompt.py request.answer: answer an open server→client
// request from a client that did not receive it. expired when nothing waited.

func init() {
	Register("request.answer", func(c Conn, rid any, params map[string]any) any {
		// str(params.get("id") or "") — falsy id collapses to "".
		requestID := ""
		if v := params["id"]; PyTruthy(v) {
			requestID = fmt.Sprint(v)
		}
		result, ok := params["result"].(map[string]any)
		if requestID == "" || !ok {
			return Err(rid, 4002, "id and an object result required")
		}
		if ResolveResponse(requestID, result) || RelayComputeHostResponse(requestID, result) {
			return OK(rid, map[string]any{"status": "ok"})
		}
		return OK(rid, map[string]any{"status": "expired"})
	})
}
