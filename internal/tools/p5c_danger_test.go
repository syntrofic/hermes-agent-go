package tools

import (
	"encoding/json"
	"os"
	"testing"
)

type dangerGolden struct {
	Group         string  `json:"group"`
	Command       string  `json:"command"`
	Hardline      bool    `json:"hardline"`
	HardlineDesc  *string `json:"hardline_desc"`
	Dangerous     bool    `json:"dangerous"`
	DangerousDesc *string `json:"dangerous_desc"`
}

func loadDangerGoldens(t *testing.T) []dangerGolden {
	t.Helper()
	b, err := os.ReadFile(p5cGolden(t, "danger.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []dangerGolden
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestOfficialHardlineGoldens(t *testing.T) {
	rows := loadDangerGoldens(t)
	var blocks, allows, missBlock, falseAllow int
	for _, row := range rows {
		v := detectCommand(row.Command)
		switch row.Group {
		case "hardline_block":
			blocks++
			if !row.Hardline {
				t.Fatalf("golden inconsistency: official did not hardline %q", row.Command)
			}
			if !v.Hardline {
				missBlock++
				t.Errorf("MISSING hardline for official block %q (got dangerous=%v desc=%q)", row.Command, v.Dangerous, v.Desc)
			}
		case "hardline_allow":
			allows++
			if row.Hardline {
				t.Fatalf("golden inconsistency: official hardlined allow %q", row.Command)
			}
			if v.Hardline {
				falseAllow++
				t.Errorf("FALSE hardline for official allow %q (desc=%q)", row.Command, v.Desc)
			}
		}
	}
	if blocks < 80 || allows < 30 {
		t.Fatalf("unexpected golden sizes block=%d allow=%d", blocks, allows)
	}
	if missBlock > 0 || falseAllow > 0 {
		t.Errorf("hardline mismatches: missed=%d false_allow=%d (of %d/%d)", missBlock, falseAllow, blocks, allows)
	}
}
