package tuigateway

import "github.com/syntrofic/hermes-agent-go/internal/battery"

// Official methods_tools.py system.battery: host battery for the status bar;
// always resolves, available=false when there is no battery or the read fails.

type systemBatteryResult struct {
	Available bool   `json:"available"`
	Percent   *int   `json:"percent"`
	Plugged   *bool  `json:"plugged"`
	Category  string `json:"category"`
}

func init() {
	Register("system.battery", func(c Conn, rid any, params map[string]any) any {
		b := battery.Read(true)
		return okResp(rid, systemBatteryResult{Available: b.Available, Percent: b.Percent, Plugged: b.Plugged, Category: battery.Category(b)})
	})
}
