package battery

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func ip(i int) *int   { return &i }
func bp(b bool) *bool { return &b }

// Port of tests/agent/test_battery.py::test_battery_category_thresholds.
func TestCategoryThresholds(t *testing.T) {
	cases := []struct {
		percent  int
		plugged  bool
		expected string
	}{{100, false, "good"}, {51, false, "good"}, {50, false, "warn"}, {21, false, "warn"}, {20, false, "bad"},
		{11, false, "bad"}, {10, false, "critical"}, {1, false, "critical"}, {5, true, "good"}}
	for _, c := range cases {
		if got := Category(Status{Available: true, Percent: ip(c.percent), Plugged: bp(c.plugged)}); got != c.expected {
			t.Errorf("%d/%v: %s want %s", c.percent, c.plugged, got, c.expected)
		}
	}
	if Category(Unavailable) != "dim" || Category(Status{Available: true}) != "dim" {
		t.Fatal("dim")
	}
}

func sysfs(t *testing.T, files map[string]string) {
	t.Helper()
	root := t.TempDir()
	for rel, v := range files {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(v), 0o644)
	}
	old := PowerSupplyPath
	PowerSupplyPath = root
	t.Cleanup(func() { PowerSupplyPath = old; ClearCache() })
	ClearCache()
}

func TestReadSysfsLikePsutil(t *testing.T) {
	sysfs(t, map[string]string{"BAT1/capacity": "40\n", "BAT0/energy_now": "125\n", "BAT0/energy_full": "1000\n",
		"BAT0/status": "Discharging\n"})
	s := Read(false)
	if !s.Available || *s.Percent != 12 || s.Plugged == nil || *s.Plugged {
		t.Fatalf("%+v", s)
	}
	sysfs(t, map[string]string{"BAT0/capacity": "77\n", "AC/online": "1\n"})
	s = Read(false)
	if *s.Percent != 77 || !*s.Plugged || Category(s) != "good" {
		t.Fatalf("%+v", s)
	}
	sysfs(t, map[string]string{"BAT0/energy_now": "625", "BAT0/energy_full": "1000"}) // 62.5 → 62 (half even)
	s = Read(false)
	if *s.Percent != 62 || s.Plugged != nil {
		t.Fatalf("%+v", s)
	}
	sysfs(t, map[string]string{"AC/online": "1"})
	if Read(false).Available {
		t.Fatal("no battery dir")
	}
	sysfs(t, map[string]string{"BAT0/status": "Full"})
	if Read(false).Available {
		t.Fatal("no capacity → psutil None")
	}
	PowerSupplyPath = filepath.Join(t.TempDir(), "missing")
	if Read(false).Available {
		t.Fatal("missing sysfs")
	}
}

// Port of test_read_battery_caches.
func TestReadCaches(t *testing.T) {
	sysfs(t, map[string]string{"BAT0/capacity": "50"})
	clock := time.Unix(1000, 0)
	now = func() time.Time { return clock }
	t.Cleanup(func() { now = time.Now })
	if *Read(true).Percent != 50 {
		t.Fatal("first")
	}
	os.WriteFile(filepath.Join(PowerSupplyPath, "BAT0/capacity"), []byte("10"), 0o644)
	if *Read(true).Percent != 50 {
		t.Fatal("cached")
	}
	if *Read(false).Percent != 10 {
		t.Fatal("fresh")
	}
	clock = clock.Add(9 * time.Second)
	os.WriteFile(filepath.Join(PowerSupplyPath, "BAT0/capacity"), []byte("30"), 0o644)
	if *Read(true).Percent != 30 {
		t.Fatal("expired")
	}
}
