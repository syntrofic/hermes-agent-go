// Package battery is official agent/battery.py over psutil's Linux
// sensors_battery (psutil 7.2.2 _pslinux.py), read straight from sysfs.
package battery

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Status is official BatteryStatus.
type Status struct {
	Available bool
	Percent   *int
	Plugged   *bool
}

// Charging is official BatteryStatus.charging.
func (s Status) Charging() bool { return s.Plugged != nil && *s.Plugged }

// Unavailable is official UNAVAILABLE.
var Unavailable = Status{}

// PowerSupplyPath is psutil's POWER_SUPPLY_PATH (tests point it at a fixture tree).
var PowerSupplyPath = "/sys/class/power_supply"

const cacheTTL = 8 * time.Second

var (
	cacheMu sync.Mutex
	cacheAt time.Time
	cached  *Status
	now     = time.Now
)

// ClearCache drops the memoised reading (official clear_cache).
func ClearCache() {
	cacheMu.Lock()
	cached = nil
	cacheMu.Unlock()
}

// Read is official read_battery(use_cache).
func Read(useCache bool) Status {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if useCache && cached != nil && now().Sub(cacheAt) < cacheTTL {
		return *cached
	}
	s := readUncached()
	cached, cacheAt = &s, now()
	return s
}

// Category is official battery_category.
func Category(s Status) string {
	if !s.Available || s.Percent == nil {
		return "dim"
	}
	if s.Charging() {
		return "good"
	}
	p := *s.Percent
	switch {
	case p <= 10:
		return "critical"
	case p <= 20:
		return "bad"
	case p <= 50:
		return "warn"
	}
	return "good"
}

// sysValue is psutil multi_bcat's int-or-string result.
type sysValue struct {
	ok    bool
	isInt bool
	i     int64
	s     string
}

func bcat(path string) sysValue {
	b, err := os.ReadFile(path)
	if err != nil {
		return sysValue{}
	}
	t := strings.TrimSpace(string(b))
	if n, err := strconv.ParseInt(t, 10, 64); err == nil {
		return sysValue{ok: true, isInt: true, i: n}
	}
	return sysValue{ok: true, s: t}
}

func multiBcat(paths ...string) sysValue {
	for _, p := range paths {
		if v := bcat(p); v.ok {
			return v
		}
	}
	return sysValue{}
}

// readUncached is official _read_battery_uncached over psutil sensors_battery.
// Any psutil exception (missing sysfs, string arithmetic) reads as unavailable.
func readUncached() Status {
	ents, err := os.ReadDir(PowerSupplyPath)
	if err != nil {
		return Unavailable
	}
	var bats []string
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, "BAT") || strings.Contains(strings.ToLower(n), "battery") {
			bats = append(bats, n)
		}
	}
	if len(bats) == 0 {
		return Unavailable
	}
	minName := bats[0]
	for _, b := range bats[1:] {
		if b < minName {
			minName = b
		}
	}
	root := filepath.Join(PowerSupplyPath, minName)
	energyNow := multiBcat(root+"/energy_now", root+"/charge_now")
	energyFull := multiBcat(root+"/energy_full", root+"/charge_full")
	var percent float64
	if energyFull.ok && energyNow.ok {
		if !energyFull.isInt || !energyNow.isInt {
			return Unavailable // psutil TypeError on str arithmetic
		}
		if energyFull.i == 0 {
			percent = 0
		} else {
			percent = 100.0 * float64(energyNow.i) / float64(energyFull.i)
		}
	} else {
		b, err := os.ReadFile(root + "/capacity")
		c := int64(-1)
		if err == nil {
			n, perr := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
			if perr != nil {
				return Unavailable // int() ValueError
			}
			c = n
		}
		if c == -1 {
			return Unavailable
		}
		percent = float64(c)
	}
	var plugged *bool
	online := multiBcat(filepath.Join(PowerSupplyPath, "AC0/online"), filepath.Join(PowerSupplyPath, "AC/online"))
	if online.ok {
		v := online.isInt && online.i == 1
		plugged = &v
	} else {
		b, _ := os.ReadFile(root + "/status")
		switch strings.ToLower(strings.TrimSpace(string(b))) {
		case "discharging":
			v := false
			plugged = &v
		case "charging", "full":
			v := true
			plugged = &v
		}
	}
	// Official: max(0, min(100, round(float(percent)))) — round half to even.
	p := int(math.Max(0, math.Min(100, math.RoundToEven(percent))))
	return Status{Available: true, Percent: &p, Plugged: plugged}
}
