package cli

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
)

func TestDashboardGatewayPlanMatchOfficial(t *testing.T) {
	b, err := os.ReadFile("../server/testdata/dashboard_gateway.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ Plan map[string]any }
	if err := json.Unmarshal(b, &fixture); err != nil {
		t.Fatal(err)
	}
	p := gatewayMigration{root: "/fixture", profiles: []migrationTarget{
		{Profile: gateway.Profile{Name: "default", Path: "/fixture", IsDefault: true}},
		{Profile: gateway.Profile{Name: "office", Path: "/fixture/profiles/office", PID: 1947}, services: []*gateway.Supervisor{{Platform: "darwin"}}},
	}}
	encoded, err := json.Marshal(p.dashboard())
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if json.Unmarshal(encoded, &got) != nil || !reflect.DeepEqual(got, fixture.Plan) {
		t.Fatal("migration preflight contract differs from official")
	}
	p.blockers = []string{"duplicate platform"}
	if p.dashboard()["eligible"] != false {
		t.Fatal("blocked migration marked eligible")
	}
}
