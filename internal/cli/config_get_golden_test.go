package cli

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

type getRow struct {
	Key    string `json:"key"`
	Mode   string `json:"mode"`
	Code   int    `json:"code"`
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
}

// TestConfigGetGolden replays `hermes config get` recorded from the original
// (scripts/config_get_golden.py) over every DEFAULT_CONFIG + seed key path.
func TestConfigGetGolden(t *testing.T) {
	home := t.TempDir()
	seed, err := os.ReadFile("../../testdata/config/seed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), seed, 0o640); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", home)
	f, err := os.Open("../../testdata/golden/config_get.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	bad := map[string]int{}
	var firstBad []string
	n := 0
	for sc.Scan() {
		var r getRow
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		args := []string{"config", "get", r.Key}
		switch r.Mode {
		case "json":
			args = []string{"config", "get", "--json", r.Key}
		case "raw":
			args = []string{"config", "get", "--raw", r.Key}
		}
		n++
		code, so, se := run(args...)
		// Python also prints an "unrecognized key" warning on stderr; compare stdout+code strictly,
		// stderr only for the not-set error.
		okErr := true
		if r.Code != 0 {
			okErr = se == r.Stderr
		}
		if code != r.Code || so != r.Stdout || !okErr {
			bad[r.Mode]++
			if len(firstBad) < 8 {
				firstBad = append(firstBad, r.Key+" ["+r.Mode+"]: want "+q(r.Stdout)+" got "+q(so))
			}
		}
	}
	t.Logf("config get golden: %d rows, mismatches %v", n, bad)
	if len(bad) > 0 {
		sort.Strings(firstBad)
		for _, s := range firstBad {
			t.Error(s)
		}
	}
}

func q(s string) string { b, _ := json.Marshal(s); return string(b) }
