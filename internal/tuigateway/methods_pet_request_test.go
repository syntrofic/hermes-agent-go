package tuigateway

import (
	"encoding/json"
	"testing"
	"time"
)

func TestOracleTUIPet(t *testing.T)     { replayOracleTUISuite(t, "tui_pet", nil) }
func TestOracleTUIRequest(t *testing.T) { replayOracleTUISuite(t, "tui_request", nil) }

func TestPetCancelMarksToken(t *testing.T) {
	PetCancelArm("tok")
	if PetIsCancelled("tok") {
		t.Fatal("armed")
	}
	b, _ := json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":1,"method":"pet.cancel","params":{"token":"tok"}}`))
	if !PetIsCancelled("tok") {
		t.Fatalf("%s", b)
	}
	PetCancelArm("tok")
}

func TestRequestAnswerDeliversPending(t *testing.T) {
	ch := ParkServerRequest("pending-1")
	done := make(chan map[string]any, 1)
	go func() {
		select {
		case r := <-ch:
			done <- r
		case <-time.After(2 * time.Second):
			done <- nil
		}
	}()
	b, _ := json.Marshal(HandleLine(`{"jsonrpc":"2.0","id":1,"method":"request.answer","params":{"id":"pending-1","result":{"choice":"yes"}}}`))
	var resp map[string]any
	json.Unmarshal(b, &resp)
	if resp["result"].(map[string]any)["status"] != "ok" {
		t.Fatalf("%s", b)
	}
	got := <-done
	if got["choice"] != "yes" {
		t.Fatalf("%v", got)
	}
}
