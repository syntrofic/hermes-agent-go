package tuigateway

import (
	"encoding/json"
	"testing"
)

func TestOracleTUIClarify(t *testing.T) {
	replayOracleTUISuite(t, "tui_clarify", func(t *testing.T, env oracleTUIEnv) {
		ResetServerRequests()
		// Cases that need a live batch park themselves via setup is hard in
		// oracle JSON; unit tests cover the lock path. Oracle covers expired /
		// missing / unknown-extra / required-field typography against official.
	})
}

func TestClarifyLockBatchRemainingAndExpire(t *testing.T) {
	ResetServerRequests()
	t.Cleanup(ResetServerRequests)
	ParkClarifyBatch("srq-batch1", []string{"q1", "q2"})

	b, _ := json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":1,"method":"clarify.lock","params":{"request_id":"srq-batch1","question_id":"q1","answer":"one"}}`))
	var resp map[string]any
	json.Unmarshal(b, &resp)
	res := resp["result"].(map[string]any)
	if res["status"] != "ok" {
		t.Fatalf("%s", b)
	}
	rem := res["remaining"].([]any)
	if len(rem) != 1 || rem[0] != "q2" {
		t.Fatalf("remaining %#v", rem)
	}

	b, _ = json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":2,"method":"clarify.lock","params":{"request_id":"srq-batch1","question_id":"q2","answer":"two"}}`))
	json.Unmarshal(b, &resp)
	res = resp["result"].(map[string]any)
	if res["status"] != "ok" {
		t.Fatalf("%s", b)
	}
	if rem = res["remaining"].([]any); len(rem) != 0 {
		t.Fatalf("last lock remaining %#v", rem)
	}

	b, _ = json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":3,"method":"clarify.lock","params":{"request_id":"srq-batch1","question_id":"q1","answer":"x"}}`))
	json.Unmarshal(b, &resp)
	res = resp["result"].(map[string]any)
	if res["status"] != "expired" {
		t.Fatalf("after settle want expired: %s", b)
	}
}

func TestClarifyLockUnknownQuestion(t *testing.T) {
	ResetServerRequests()
	t.Cleanup(ResetServerRequests)
	ParkClarifyBatch("srq-batch2", []string{"q1"})
	b, _ := json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":1,"method":"clarify.lock","params":{"request_id":"srq-batch2","question_id":"nope","answer":"x"}}`))
	var resp map[string]any
	json.Unmarshal(b, &resp)
	errObj := resp["error"].(map[string]any)
	if errObj["code"].(float64) != 4002 || errObj["message"] != "unknown question_id 'nope'" {
		t.Fatalf("%s", b)
	}
}
