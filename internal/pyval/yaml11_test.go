package pyval

import (
	"math"
	"testing"
)

// Expected values recorded from official hermes_yaml.safe_load (ruamel, YAML 1.1) in v0.23.6.
func TestYAML11PlainScalarsMatchOfficial(t *testing.T) {
	cases := []struct {
		in   string
		want any
	}{
		{"y", true}, {"Y", true}, {"n", false}, {"yes", true}, {"Yes", true}, {"YES", true}, {"yEs", "yEs"},
		{"no", false}, {"on", true}, {"On", true}, {"OFF", false}, {"off", false}, {"true", true}, {"True", true},
		{"TRUE", true}, {"tRue", "tRue"}, {"~", nil}, {"null", nil}, {"Null", nil}, {"NULL", nil}, {"", nil},
		{"010", int64(8)}, {"0o10", "0o10"}, {"0x1F", int64(31)}, {"0b101", int64(5)}, {"1_000", int64(1000)},
		{"1:30", int64(90)}, {"+5", int64(5)}, {"-0", int64(0)}, {"1e5", 100000.0}, {"1.0e5", 100000.0},
		{"1.5", 1.5}, {".5", 0.5}, {"5.", 5.0}, {".inf", math.Inf(1)}, {"-.Inf", math.Inf(-1)},
		{"0.1_0", 0.1}, {"1,000", "1,000"}, {"'yes'", "yes"}, {"\"0x1F\"", "0x1F"},
	}
	for _, c := range cases {
		v, err := FromYAML([]byte("k: " + c.in + "\n"))
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		got := v.(*Map).M["k"]
		if JSONDumps(got) != JSONDumps(c.want) {
			t.Errorf("%q: got %#v want %#v", c.in, got, c.want)
		}
	}
	for _, s := range []string{".nan", ".NaN"} {
		v, _ := FromYAML([]byte("k: " + s + "\n"))
		if f, ok := v.(*Map).M["k"].(float64); !ok || !math.IsNaN(f) {
			t.Errorf("%q: want NaN", s)
		}
	}
}
