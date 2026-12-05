package plugins

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// CODE_EXEMPT_PATTERN_IDS — official plugins_install_scan (exempt on code files).
var codeExemptPatternIDs = map[string]bool{
	"python_environ_get_secret": true, "python_getenv_secret": true, "python_os_environ": true,
	"node_process_env": true, "ruby_env_secret": true, "env_exfil_httpx": true,
	"env_exfil_requests": true, "env_exfil_fetch": true, "env_exfil_curl": true,
	"env_exfil_wget": true, "context_exfil": true, "send_to_url": true, "fake_policy": true,
	"agent_config_mod": true, "agent_config_contract": true, "encoded_exfil": true,
}

// SEVERITY_REMAP — official plugins_install_scan.
var contentSeverityRemap = map[string]string{
	"hermes_env_access": "medium",
	"curl_pipe_shell":   "high",
}

var codeFileExt = map[string]bool{
	".py": true, ".js": true, ".ts": true, ".sh": true, ".bash": true,
	".rb": true, ".pl": true, ".php": true,
}

var scannableExt = map[string]bool{
	".bash": true, ".cfg": true, ".conf": true, ".css": true, ".html": true,
	".ini": true, ".jl": true, ".js": true, ".json": true, ".md": true,
	".php": true, ".pl": true, ".py": true, ".r": true, ".rb": true,
	".sh": true, ".tex": true, ".toml": true, ".ts": true, ".txt": true,
	".xml": true, ".yaml": true, ".yml": true,
}

var (
	compiledThreatOnce sync.Once
	compiledThreat     []compiledPat
	compileThreatErrs  []string
)

type compiledPat struct {
	id, severity, category string
	re                     *regexp.Regexp
}

func compiledContentThreats() []compiledPat {
	compiledThreatOnce.Do(func() {
		for _, p := range contentThreatPatterns {
			pat := p.Pattern
			// Official compiles with IGNORECASE; (?-i:...) groups stay case-sensitive.
			if !strings.HasPrefix(pat, "(?i)") && !strings.HasPrefix(pat, "(?i:") {
				pat = "(?i)" + pat
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				compileThreatErrs = append(compileThreatErrs, p.ID+": "+err.Error())
				continue
			}
			compiledThreat = append(compiledThreat, compiledPat{
				id: p.ID, severity: p.Severity, category: p.Category, re: re,
			})
		}
	})
	return compiledThreat
}

// ThreatCompileErrors lists pattern ids that failed RE2 compile (tests assert empty).
func ThreatCompileErrors() []string {
	compiledContentThreats()
	return append([]string{}, compileThreatErrs...)
}

// ScanPluginContent is official scan_file content threats for plugins (skill=false):
// critical/high (RE2 + regexp2 lookaround) plus medium/low (same upstream text).
// Findings never carry match text; ids only. Validate still flags critical/high only.
func ScanPluginContent(pluginDir string) []ScanFinding {
	patterns := compiledContentThreats()
	var findings []ScanFinding
	pluginDir = filepath.Clean(pluginDir)
	_ = filepath.WalkDir(pluginDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if scanExcludedDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if !underDir(pluginDir, path) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if !scannableExt[ext] && name != "SKILL.md" {
			return nil
		}
		if info.Size() > 2_000_000 {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		// Skip obvious binary.
		if len(data) > 0 {
			n := len(data)
			if n > 8192 {
				n = 8192
			}
			for i := 0; i < n; i++ {
				if data[i] == 0 {
					return nil
				}
			}
		}
		rel := filepath.ToSlash(mustRel(pluginDir, path))
		isCode := codeFileExt[ext]
		text := strings.TrimPrefix(string(data), "\ufeff")
		lines := strings.Split(text, "\n")
		seen := map[string]bool{} // pattern_id only for report dedupe across lines
		lookahead := compiledContentThreatsLookahead()
		mediumLow := compiledContentThreatsMediumLow()
		for _, line := range lines {
			for _, p := range patterns {
				if isCode && codeExemptPatternIDs[p.id] {
					continue
				}
				if !p.re.MatchString(line) {
					continue
				}
				sev := p.severity
				if rem, ok := contentSeverityRemap[p.id]; ok {
					sev = rem
				}
				key := p.id // dedupe by id; summaries never echo match text
				if seen[key] {
					continue
				}
				seen[key] = true
				findings = append(findings, ScanFinding{
					PatternID:   p.id,
					Severity:    sev,
					Category:    p.category,
					File:        "",
					Description: "",
				})
			}
			for _, p := range lookahead {
				if isCode && codeExemptPatternIDs[p.id] {
					continue
				}
				if !lookaheadMatch(p.re, line) {
					continue
				}
				sev := p.severity
				if rem, ok := contentSeverityRemap[p.id]; ok {
					sev = rem
				}
				if seen[p.id] {
					continue
				}
				seen[p.id] = true
				findings = append(findings, ScanFinding{
					PatternID:   p.id,
					Severity:    sev,
					Category:    p.category,
					File:        "",
					Description: "",
				})
			}
			for _, p := range mediumLow {
				if isCode && codeExemptPatternIDs[p.id] {
					continue
				}
				if !mediumLowMatch(p, line) {
					continue
				}
				sev := p.severity
				if rem, ok := contentSeverityRemap[p.id]; ok {
					sev = rem
				}
				if seen[p.id] {
					continue
				}
				seen[p.id] = true
				findings = append(findings, ScanFinding{
					PatternID:   p.id,
					Severity:    sev,
					Category:    p.category,
					File:        "",
					Description: "",
				})
			}
		}
		_ = rel
		return nil
	})
	return findings
}

func mustRel(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.Base(path)
	}
	return rel
}

// ScanPlugin combines structure + content threat subsets (official scan_plugin shape).
func ScanPlugin(pluginDir string) ScanResult {
	structRes := ScanPluginStructure(pluginDir)
	content := ScanPluginContent(pluginDir)
	all := append(append([]ScanFinding{}, structRes.Findings...), content...)
	return ScanResult{Verdict: determineVerdict(all), Findings: all}
}
