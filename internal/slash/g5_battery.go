package slash

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Battery is agent.battery.BatteryStatus.
type Battery struct {
	Available bool
	Percent   *int
	Plugged   *bool
}

// Format is agent.battery.format_battery: "🔋 82%" / "⚡ 82%", empty when N/A.
func (b Battery) Format() string {
	if !b.Available || b.Percent == nil {
		return ""
	}
	glyph := "\U0001f50b"
	if b.Plugged != nil && *b.Plugged {
		glyph = "\u26a1"
	}
	return glyph + " " + strconv.Itoa(*b.Percent) + "%"
}

// powerSupplyRoot is psutil's POWER_SUPPLY_PATH (var for tests).
var powerSupplyRoot = "/sys/class/power_supply"

// ReadBattery is agent.battery.read_battery(use_cache=False) on Linux, following
// psutil.sensors_battery: the first BAT*/"battery" supply; percent from energy or
// charge now/full (else capacity); plugged from AC0/AC online, else status.
func ReadBattery() Battery {
	entries, err := os.ReadDir(powerSupplyRoot)
	if err != nil {
		return Battery{}
	}
	var bats []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "BAT") || strings.Contains(strings.ToLower(n), "battery") {
			bats = append(bats, n)
		}
	}
	if len(bats) == 0 {
		return Battery{}
	}
	sort.Strings(bats)
	root := filepath.Join(powerSupplyRoot, bats[0])
	readNum := func(names ...string) (float64, bool) {
		for _, n := range names {
			b, err := os.ReadFile(filepath.Join(root, n))
			if err != nil {
				continue
			}
			if v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil {
				return v, true
			}
		}
		return 0, false
	}
	now, okNow := readNum("energy_now", "charge_now")
	full, okFull := readNum("energy_full", "charge_full")
	var pct float64
	switch {
	case okNow && okFull:
		if full != 0 { // ZeroDivisionError → 0.0
			pct = 100.0 * now / full
		}
	default:
		c, ok := readNum("capacity")
		if !ok {
			return Battery{}
		}
		pct = c
	}
	p := int(math.Max(0, math.Min(100, math.RoundToEven(pct))))
	b := Battery{Available: true, Percent: &p}
	var plugged *bool
	for _, ac := range []string{"AC0/online", "AC/online"} {
		if raw, err := os.ReadFile(filepath.Join(powerSupplyRoot, ac)); err == nil {
			v := strings.TrimSpace(string(raw)) == "1"
			plugged = &v
			break
		}
	}
	if plugged == nil {
		if raw, err := os.ReadFile(filepath.Join(root, "status")); err == nil {
			switch strings.ToLower(strings.TrimSpace(string(raw))) {
			case "charging", "full":
				v := true
				plugged = &v
			case "discharging":
				v := false
				plugged = &v
			}
		}
	}
	b.Plugged = plugged
	return b
}
