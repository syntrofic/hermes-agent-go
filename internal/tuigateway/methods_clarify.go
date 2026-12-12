package tuigateway

import (
	"encoding/json"
	"fmt"
)

// Official methods_prompt.py clarify.lock: lock one answer of a batch clarify
// request (editable until every question is locked).

func init() {
	Register("clarify.lock", func(c Conn, rid any, params map[string]any) any {
		requestID := ""
		if PyTruthy(params["request_id"]) {
			requestID = fmt.Sprint(params["request_id"])
		}
		questionID := ""
		if PyTruthy(params["question_id"]) {
			questionID = fmt.Sprint(params["question_id"])
		}
		if requestID == "" || questionID == "" {
			return Err(rid, 4002, "request_id and question_id required")
		}
		var answer any
		if raw, ok := params["answer"]; ok {
			if raw == nil {
				answer = nil
			} else if s, ok := raw.(string); ok {
				answer = s
			} else {
				b, _ := json.Marshal(raw)
				answer = string(b)
			}
		} else {
			answer = "" // params.get("answer", "")
		}
		if proxied := lockComputeHostClarify(rid, requestID, questionID, answer); proxied != nil {
			return proxied
		}
		remaining, err := LockAnswer(requestID, questionID, answer)
		if err != nil {
			return Err(rid, 4002, err.Error())
		}
		if remaining == nil {
			return OK(rid, map[string]any{"status": "expired"})
		}
		out := make([]any, len(remaining))
		for i, q := range remaining {
			out[i] = q
		}
		return OK(rid, map[string]any{"status": "ok", "remaining": out})
	})
}

// lockComputeHostClarify is the hosted-room proxy; nil until that stack lands.
func lockComputeHostClarify(rid any, requestID, questionID string, answer any) any {
	return nil
}
