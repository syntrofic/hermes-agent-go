package skills

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type threatPattern struct {
	ID, Severity, Category, Description, Pattern string
	IgnoreCase                                   bool
}

var sourcePrefixAliases = []string{"skills-sh/", "skills.sh/", "skils-sh/", "skils.sh/"}

var severityOrder = map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}

var installPolicy = map[string][3]string{
	"builtin":       {"allow", "allow", "allow"},
	"trusted":       {"allow", "allow", "block"},
	"community":     {"allow", "block", "block"},
	"agent-created": {"allow", "allow", "ask"},
}

var verdictIndex = map[string]int{"safe": 0, "caution": 1, "dangerous": 2}

// Finding is official skills_guard.Finding.
type Finding struct {
	PatternID   string `json:"pattern_id"`
	Severity    string `json:"severity"`
	Category    string `json:"category"`
	File        string `json:"file"`
	Line        int    `json:"line"`
	Match       string `json:"match"`
	Description string `json:"description"`
}

// SkillScanResult is official ScanResult.
type SkillScanResult struct {
	SkillName, Source, TrustLevel, Verdict string
	Findings                               []Finding
	ScannedAt, Summary                     string
}

// SkillThreatCompileErrors lists patterns that failed to compile.
func SkillThreatCompileErrors() []string {
	compiledSkillThreats()
	return append([]string{}, compileSkillErrs...)
}

// ResolveTrustLevel is official _resolve_trust_level.
func ResolveTrustLevel(source string) string {
	src := source
	for _, p := range sourcePrefixAliases {
		if strings.HasPrefix(source, p) {
			src = source[len(p):]
			break
		}
	}
	if src == "agent-created" {
		return "agent-created"
	}
	if src == "official" {
		return "builtin"
	}
	for t := range trustedRepos {
		if src == t || strings.HasPrefix(src, t+"/") {
			return "trusted"
		}
	}
	return "community"
}

// UntrustedScanSource is official hermes_cli.skills_hub._untrusted_scan_source.
func UntrustedScanSource(candidate, fallback string) string {
	for _, value := range []string{candidate, fallback} {
		if value != "" {
			tl := ResolveTrustLevel(value)
			if tl != "builtin" && tl != "agent-created" {
				return value
			}
		}
	}
	return "community"
}

func determineVerdict(findings []Finding) string {
	sev := map[string]bool{}
	for _, f := range findings {
		sev[f.Severity] = true
	}
	if sev["critical"] {
		return "dangerous"
	}
	if sev["high"] {
		return "caution"
	}
	return "safe"
}

func buildSummary(name, verdict string, findings []Finding) string {
	if len(findings) == 0 {
		return name + ": clean scan, no threats detected"
	}
	cats := map[string]bool{}
	for _, f := range findings {
		cats[f.Category] = true
	}
	var keys []string
	for k := range cats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return fmt.Sprintf("%s: %s — %d finding(s) in %s", name, verdict, len(findings), strings.Join(keys, ", "))
}

// ShouldAllowInstall is official should_allow_install. allowed: 1=true, 0=false, -1=ask.
func ShouldAllowInstall(r SkillScanResult, force bool) (allowed int, reason string) {
	pol, ok := installPolicy[r.TrustLevel]
	if !ok {
		pol = installPolicy["community"]
	}
	vi := verdictIndex[r.Verdict]
	if _, ok := verdictIndex[r.Verdict]; !ok {
		vi = 2
	}
	decision := pol[vi]
	n := len(r.Findings)
	hardBlock := r.Verdict == "dangerous" && (r.TrustLevel == "community" || r.TrustLevel == "trusted")
	if decision == "allow" {
		return 1, fmt.Sprintf("Allowed (%s source, %s verdict)", r.TrustLevel, r.Verdict)
	}
	if force && !hardBlock {
		return 1, fmt.Sprintf("Force-installed despite %s verdict (%d findings)", r.Verdict, n)
	}
	if decision == "ask" {
		return -1, fmt.Sprintf("Requires confirmation (%s source + %s verdict, %d findings)", r.TrustLevel, r.Verdict, n)
	}
	blocked := fmt.Sprintf("Blocked (%s source + %s verdict, %d findings). ", r.TrustLevel, r.Verdict, n)
	if hardBlock {
		return 0, blocked + "--force does not override a dangerous verdict."
	}
	return 0, blocked + "Use --force to override."
}

// FormatScanReport is official format_scan_report.
func FormatScanReport(r SkillScanResult) string {
	lines := []string{fmt.Sprintf("Scan: %s (%s/%s)  Verdict: %s", r.SkillName, r.Source, r.TrustLevel, strings.ToUpper(r.Verdict))}
	if len(r.Findings) > 0 {
		fs := append([]Finding(nil), r.Findings...)
		sort.SliceStable(fs, func(i, j int) bool {
			return severityOrder[fs[i].Severity] < severityOrder[fs[j].Severity]
		})
		for _, f := range fs {
			match := skillExcerpt(f.Match, 60)
			loc := fmt.Sprintf("%s:%d", f.File, f.Line)
			lines = append(lines, fmt.Sprintf("  %-8s %-14s %-30s \"%s\"",
				strings.ToUpper(f.Severity), f.Category, loc, match))
		}
		lines = append(lines, "")
	}
	allowed, reason := ShouldAllowInstall(r, false)
	status := "BLOCKED"
	if allowed == 1 {
		status = "ALLOWED"
	} else if allowed == -1 {
		status = "NEEDS CONFIRMATION"
	}
	lines = append(lines, fmt.Sprintf("Decision: %s — %s", status, reason))
	return strings.Join(lines, "\n")
}

// ScanSkill applies the bundle structure, content and skill-only credential checks.
func ScanSkill(skillPath, source string, trustLevel string) SkillScanResult {
	name := filepath.Base(skillPath)
	trust := trustLevel
	if trust == "" {
		trust = ResolveTrustLevel(source)
	}
	findings := inspectSkillFiles(skillPath)
	if trust == "community" {
		for i := range findings {
			f := &findings[i]
			if (f.PatternID == "sudo_usage" || f.PatternID == "bind_all_interfaces") && strings.HasSuffix(strings.ToLower(f.File), ".md") && (f.Severity == "critical" || f.Severity == "high") {
				f.Severity = "medium"
				f.Description += " (not executed on install; informational)"
			}
		}
	}
	verdict := determineVerdict(findings)
	return SkillScanResult{
		SkillName: name, Source: source, TrustLevel: trust, Verdict: verdict,
		Findings: findings, ScannedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"),
		Summary: buildSummary(name, verdict, findings),
	}
}

// FormatASTReport groups deep audit diagnostics by file in upstream tuple order.
func FormatASTReport(findings []ASTFinding, skillName string) string {
	header := "AST deep scan"
	if skillName != "" {
		header = "AST deep scan: " + skillName
	}
	if len(findings) == 0 {
		return header + "\n  No dynamic import/access patterns detected."
	}
	lines := []string{header, fmt.Sprintf("  %d finding(s):", len(findings))}
	cur := ""
	sorted := append([]ASTFinding(nil), findings...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].File != sorted[j].File {
			return sorted[i].File < sorted[j].File
		}
		if sorted[i].Line != sorted[j].Line {
			return sorted[i].Line < sorted[j].Line
		}
		if sorted[i].PatternID != sorted[j].PatternID {
			return sorted[i].PatternID < sorted[j].PatternID
		}
		return sorted[i].Desc < sorted[j].Desc
	})
	for _, f := range sorted {
		if f.File != cur {
			cur = f.File
			lines = append(lines, "  "+f.File)
		}
		lines = append(lines, fmt.Sprintf("    L%d  %s  — %s", f.Line, f.PatternID, f.Desc))
	}
	lines = append(lines, "", "  Note: diagnostic hints for human review, not security verdicts.")
	return strings.Join(lines, "\n")
}

// ASTFinding is one skills_ast_audit finding.
type ASTFinding struct {
	File, PatternID, Desc string
	Line                  int
}
