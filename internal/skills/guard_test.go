package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestGuardPatternsCompile(t *testing.T) {
	if errs := SkillThreatCompileErrors(); len(errs) > 0 {
		t.Fatal(errs)
	}
	patterns := compiledSkillThreats()
	n := 0
	for _, p := range patterns {
		if p.extended != nil {
			n++
			if p.extended.MatchTimeout != skillMatchTimeout {
				t.Fatal(p.ID)
			}
		}
	}
	if len(patterns) != 135 || n == 0 {
		t.Fatalf("compiled %d (extended %d)", len(patterns), n)
	}
	probe, err := compileSkillMatcher("^(a+)+$")
	if err != nil {
		t.Fatal(err)
	}
	probe.MatchTimeout = 1
	findings := scanSkillPatterns(strings.Repeat("a", 64)+"!", "test", ".txt", []compiledPat{{extended: probe}})
	if len(findings) != 1 || findings[0].PatternID != "scanner_error" || determineVerdict(findings) != "dangerous" {
		t.Fatal(findings)
	}
}

func TestOracleSkillsGuard(t *testing.T) {
	data, err := os.ReadFile("../../testdata/golden/oracle/skills_guard.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Rel, Source, Verdict, Summary, Report string
		File                                        []byte
		Findings                                    []struct {
			ID                                           string `json:"pattern_id"`
			Severity, Category, File, Match, Description string
			Line                                         int
		}
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 50 {
		t.Fatal(len(cases))
	}
	dir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			p := filepath.Join(dir, tc.Rel)
			if err := os.WriteFile(p, tc.File, 0600); err != nil {
				t.Fatal(err)
			}
			result := ScanSkill(p, tc.Source, "")
			if report := FormatScanReport(result); report != tc.Report || tc.Verdict != result.Verdict || tc.Summary != result.Summary {
				t.Fatalf("got %s\n%s\nexpected %s\n%s", result.Summary, report, tc.Summary, tc.Report)
			}
			var want []Finding
			for _, f := range tc.Findings {
				want = append(want, Finding{f.ID, f.Severity, f.Category, f.File, f.Line, f.Match, f.Description})
			}
			if !reflect.DeepEqual(result.Findings, want) {
				t.Fatalf("got %#v want %#v", result.Findings, want)
			}
		})
	}
}

func TestSkillGuardStructure(t *testing.T) {
	path := t.TempDir()
	target := filepath.Join(t.TempDir(), "hidden.sh")
	if err := os.WriteFile(target, []byte("sudo help"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(path, "external.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "bad.exe"), []byte("binary"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, ".skillignore"), []byte("*\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result := ScanSkill(path, "community", "")
	if result.Verdict != "dangerous" || strings.Contains(FormatScanReport(result), "sudo help") {
		t.Fatal(result)
	}
	if ok, _ := ShouldAllowInstall(result, true); ok != 0 {
		t.Fatal("force allowed a dangerous skill")
	}
	hits := map[string]bool{}
	for _, f := range result.Findings {
		hits[f.PatternID] = true
	}
	for _, id := range []string{"symlink_escape", "binary_file", "unexpected_executable"} {
		if !hits[id] {
			t.Error(id)
		}
	}
}
