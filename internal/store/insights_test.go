package store

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInsightsFormatsMatchOfficial(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	old := time.Local
	time.Local = time.UTC
	defer func() { time.Local = old }()
	load := func(path string) []byte {
		data, err := os.ReadFile("../../testdata/" + path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var fixture struct {
		Now      int64
		Insights []struct {
			Days                      int
			Source, Terminal, Gateway string
		}
	}
	if err := json.Unmarshal(load("golden/sessions_views.json"), &fixture); err != nil || len(fixture.Insights) == 0 {
		t.Fatal("missing insights fixture", err)
	}
	path := filepath.Join(home, "state.db")
	if err := os.WriteFile(path, load("store/sessions_fixture.db"), 0o600); err != nil {
		t.Fatal(err)
	}
	writer, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = writer.SQL.Exec(string(load("store/session_insights_seed.sql")))
	writer.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, cc := range fixture.Insights {
		report, err := db.SessionInsights(cc.Days, cc.Source, time.Unix(fixture.Now, 0))
		if err != nil {
			t.Fatal(err)
		}
		for _, pair := range [][2]string{{report.Terminal(), cc.Terminal}, {report.Gateway(), cc.Gateway}} {
			if pair[0] == pair[1] {
				continue
			}
			got, want := strings.Split(pair[0], "\n"), strings.Split(pair[1], "\n")
			i := 0
			for i < min(len(got), len(want)) && got[i] == want[i] {
				i++
			}
			t.Errorf("days=%d source=%q line=%d: got %q, want %q", cc.Days, cc.Source, i+1, got[i:min(i+3, len(got))], want[i:min(i+3, len(want))])
		}
	}
}

func TestInsightsPrices(t *testing.T) {
	prices := insightCatalog{dir: t.TempDir()}
	if len(insightRates()) != 104 {
		t.Fatalf("incomplete snapshot: %d rates", len(insightRates()))
	}
	for _, tc := range []struct {
		model, provider string
		usage           insightTokens
		amount          float64
		status          string
	}{
		{"google/gemini-2.5-pro", "", insightTokens{Input: 200000}, 0.25, "estimated"},
		{"gemini-2.5-pro", "vertex-ai", insightTokens{Input: 200001, Output: 100}, 0.5015025, "estimated"},
		{"claude-sonnet-4.5", "anthropic", insightTokens{Input: 1000}, 0.003, "estimated"},
		{"deepseek-chat", "deepseek", insightTokens{Write: 10}, 0, "unknown"},
		{"unknown", "openai-codex", insightTokens{Input: 1}, 0, "included"},
		{"unknown", "custom", insightTokens{Input: 1}, 0, "unknown"},
	} {
		amount, status := prices.lookup(tc.model, tc.provider, "").cost(tc.usage)
		if math.Abs(amount-tc.amount) > 1e-10 || status != tc.status {
			t.Errorf("%s %s: %.9f/%s want %.9f/%s", tc.model, tc.provider, amount, status, tc.amount, tc.status)
		}
	}
	for amount, label := range map[float64]string{0: "$0.00", 0.00005: "~$<0.0001", 0.00015: "~$0.0002", 0.00456: "~$0.0046", 0.125: "~$0.12", 1.256: "~$1.26"} {
		if got := insightCost(amount); got != label {
			t.Errorf("cost %f got %q want %q", amount, got, label)
		}
	}
}
