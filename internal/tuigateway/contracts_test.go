package tuigateway

import (
	"encoding/json"
	"os"
	"testing"
)

// TestContractProbesMatchOfficial replays the v0.23.6 validate_params corpus
// (scripts/dump_tui_contracts.py) through the real dispatcher for every
// registered method, and through contractProblem for the rest.
func TestContractProbesMatchOfficial(t *testing.T) {
	b, err := os.ReadFile("../../testdata/golden/tui_contract_probes.json")
	if err != nil {
		t.Fatal(err)
	}
	var probes []struct {
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		Problem *string         `json:"problem"`
	}
	if err := json.Unmarshal(b, &probes); err != nil {
		t.Fatal(err)
	}
	if len(probes) < 500 {
		t.Fatalf("only %d probes", len(probes))
	}
	for _, p := range probes {
		ord, err := parseOrdered(p.Params)
		if err != nil {
			t.Fatal(err)
		}
		got := contractProblem(p.Method, ord)
		want := ""
		if p.Problem != nil {
			want = *p.Problem
		}
		if got != want {
			t.Fatalf("%s %s\n got %q\nwant %q", p.Method, p.Params, got, want)
		}
		if _, registered := Lookup(p.Method); registered && want != "" && p.Method != "gateway.ping" {
			line := `{"jsonrpc":"2.0","id":7,"method":"` + p.Method + `","params":` + string(p.Params) + `}`
			resp, _ := json.Marshal(HandleLine(line))
			exp, _ := json.Marshal(errResp(float64(7), 4000, want))
			if string(resp) != string(exp) {
				t.Fatalf("dispatch %s\n got %s\nwant %s", line, resp, exp)
			}
		}
	}
}

func TestEveryRegisteredMethodHasOfficialContract(t *testing.T) {
	for _, m := range Methods() {
		if m == "gateway.ping" || len(m) > 14 && m[:14] == "test.registry." {
			continue // WS-inline reader / test doubles (official: no contract either)
		}
		if !HasContract(m) {
			t.Errorf("registered method %q has no v0.23.6 contract", m)
		}
	}
}
