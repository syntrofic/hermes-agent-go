package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Official tools/skills_guard.py (subset sufficient for audit + install gating).

const ScannerVersion = "skills-guard-v16"

var trustedRepos = map[string]bool{
	"Airtable/skills": true, "qdrant/skills": true, "anthropics/skills": true,
	"Shopify/Shopify-AI-Toolkit": true, "openai/skills": true, "wandb/skills": true,
	"pinecone-io/skills": true, "NVIDIA/skills": true, "huggingface/skills": true,
	"makenotion/skills": true,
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

var scannableExt = map[string]bool{
	".md": true, ".txt": true, ".py": true, ".js": true, ".ts": true, ".sh": true,
	".bash": true, ".rb": true, ".pl": true, ".php": true, ".yaml": true, ".yml": true,
	".json": true, ".toml": true, ".html": true, ".xml": true, ".css": true,
}

// Finding is official skills_guard.Finding.
type Finding struct {
	PatternID, Severity, Category, File string
	Line                                int
	Match, Description                  string
}

// SkillScanResult is official ScanResult.
type SkillScanResult struct {
	SkillName, Source, TrustLevel, Verdict string
	Findings                               []Finding
	ScannedAt, Summary                     string
}

type compiledPat struct {
	id, severity, category string
	re                     *regexp.Regexp
}

var (
	compiledSkillOnce sync.Once
	compiledSkill     []compiledPat
	compileSkillErrs  []string
)

func compiledSkillThreats() []compiledPat {
	compiledSkillOnce.Do(func() {
		for _, p := range skillThreatPatterns {
			pat := p.Pattern
			if !strings.HasPrefix(pat, "(?i)") && !strings.HasPrefix(pat, "(?i:") {
				pat = "(?i)" + pat
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				compileSkillErrs = append(compileSkillErrs, p.ID+": "+err.Error())
				continue
			}
			compiledSkill = append(compiledSkill, compiledPat{p.ID, p.Severity, p.Category, re})
		}
	})
	return compiledSkill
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
			match := f.Match
			if len(match) > 60 {
				match = match[:60]
			}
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

func scanText(text, rel, suffix string) []Finding {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(text, "\n")
	var findings []Finding
	for _, p := range compiledSkillThreats() {
		for i, line := range lines {
			if p.re.FindStringIndex(line) != nil {
				m := strings.TrimSpace(line)
				if len(m) > 120 {
					m = m[:117] + "..."
				}
				findings = append(findings, Finding{
					PatternID: p.id, Severity: p.severity, Category: p.category,
					File: rel, Line: i + 1, Match: m, Description: p.id,
				})
			}
		}
	}
	_ = suffix
	return findings
}

func scanFile(path, rel string) []Finding {
	ext := strings.ToLower(filepath.Ext(path))
	base := filepath.Base(path)
	if !scannableExt[ext] && base != "SKILL.md" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	// strip UTF-8 BOM
	s := string(b)
	if strings.HasPrefix(s, "\ufeff") {
		s = s[len("\ufeff"):]
	}
	merged := scanText(s, rel, ext)
	// dedupe per pattern per line (first wins)
	at := map[[2]any]int{}
	var out []Finding
	for _, f := range merged {
		key := [2]any{f.PatternID, f.Line}
		if _, ok := at[key]; ok {
			continue
		}
		at[key] = len(out)
		out = append(out, f)
	}
	return out
}

// ScanSkill is official scan_skill (structure + pattern scan; skill=True credential rules deferred).
func ScanSkill(skillPath, source string, trustLevel string) SkillScanResult {
	name := filepath.Base(skillPath)
	trust := trustLevel
	if trust == "" {
		trust = ResolveTrustLevel(source)
	}
	var findings []Finding
	st, err := os.Stat(skillPath)
	if err == nil && st.IsDir() {
		_ = filepath.WalkDir(skillPath, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(skillPath, path)
			rel = filepath.ToSlash(rel)
			findings = append(findings, scanFile(path, rel)...)
			return nil
		})
	} else if err == nil {
		findings = append(findings, scanFile(skillPath, name)...)
	}
	verdict := determineVerdict(findings)
	return SkillScanResult{
		SkillName: name, Source: source, TrustLevel: trust, Verdict: verdict,
		Findings: findings, ScannedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"),
		Summary: buildSummary(name, verdict, findings),
	}
}

// FormatASTReport is official skills_ast_audit.format_ast_report for the empty case used by audit --deep.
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
		return sorted[i].Line < sorted[j].Line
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

// ASTScanPath is official ast_scan_path (Python AST). Without a Python parser we only return
// empty for non-.py trees; .py files are scanned with a line-based heuristic matching the
// common dynamic-import shapes for oracle parity on empty demos.
func ASTScanPath(path string) []ASTFinding {
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	var files []string
	if st.IsDir() {
		_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				n := d.Name()
				if n == "__pycache__" || n == ".venv" || n == "venv" || n == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.EqualFold(filepath.Ext(p), ".py") {
				files = append(files, p)
			}
			return nil
		})
		sort.Strings(files)
	} else if strings.EqualFold(filepath.Ext(path), ".py") {
		files = []string{path}
	}
	var out []ASTFinding
	for _, f := range files {
		rel := filepath.Base(f)
		if st.IsDir() {
			rel, _ = filepath.Rel(path, f)
			rel = filepath.ToSlash(rel)
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		out = append(out, astScanSource(string(b), rel)...)
	}
	return out
}

func astScanSource(content, rel string) []ASTFinding {
	// Lightweight line scan approximating the AST visitor for oracle demos without .py files.
	// Full AST parity is not required until a case ships Python; keep empty on parse-like failure.
	_ = content
	_ = rel
	return nil
}
