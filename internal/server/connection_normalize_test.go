package server

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestWebappGatewayNormalizeOfficial(t *testing.T) {
	var fixtures struct {
		Inputs, Expected     gatewayRecord
		SaveRegistry         gatewayRecord
		Saves, ExpectedSaves []gatewayRecord
	}
	b, err := os.ReadFile("testdata/gateway_connections_normalize.json")
	if err != nil || json.Unmarshal(b, &fixtures) != nil || len(fixtures.Inputs) != 7 || len(fixtures.Saves) != 22 {
		t.Fatal("incomplete shared registry fixture")
	}
	compare := func(key any, got, want any) {
		b, _ := json.Marshal(got)
		var value any
		if json.Unmarshal(b, &value) != nil || !reflect.DeepEqual(value, want) {
			t.Errorf("official fixture mismatch at %v", key)
		}
	}
	for key, v := range fixtures.Inputs {
		raw, _ := v.(gatewayRecord)
		compare(key, normalizeGatewayRegistry(raw), fixtures.Expected[key])
	}
	reg := normalizeGatewayRegistry(fixtures.SaveRegistry)
	for i, data := range fixtures.Saves {
		old := gatewayFind(reg, gatewayText(data["id"]))
		entry, err := gatewayNormalizeEdit(gatewayMergeEdit(data, old), reg)
		got := gatewayRecord{"entry": entry}
		if err != nil {
			got = gatewayRecord{"error": err.Error()}
		}
		compare(i, got, fixtures.ExpectedSaves[i])
	}
}
