package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxPluginFileCount    = 400
	maxPluginTotalSizeKB  = 10 * 1024
	maxPluginSingleFileKB = 1024
)

var suspiciousBinaryExt = map[string]bool{
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".bin": true,
	".dat": true, ".com": true, ".msi": true, ".dmg": true, ".app": true,
	".deb": true, ".rpm": true,
}

var scanExcludedDirs = map[string]bool{
	".git": true, "__pycache__": true, "node_modules": true, ".venv": true, "venv": true,
	".mypy_cache": true, ".pytest_cache": true, ".ruff_cache": true, ".tox": true,
}

// ScanFinding is one structural (or later content) finding; Match must never
// hold secret material in reports — prefer pattern ids in summaries.
type ScanFinding struct {
	PatternID   string
	Severity    string
	Category    string
	File        string
	Description string
}

// ScanResult is the structure-only subset of official scan_plugin.
type ScanResult struct {
	Verdict  string
	Findings []ScanFinding
}

func determineVerdict(findings []ScanFinding) string {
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

// ScanPluginStructure is official _check_plugin_structure (+ loose bytecode)
// without content threat patterns or git ls-files. Read-only; refuses symlink escape.
func ScanPluginStructure(pluginDir string) ScanResult {
	var findings []ScanFinding
	pluginDir = filepath.Clean(pluginDir)
	fileCount := 0
	var totalSize int64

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
		rel, err := filepath.Rel(pluginDir, path)
		if err != nil || !underDir(pluginDir, path) {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return nil
		}
		fileCount++
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(path)
			if err != nil {
				findings = append(findings, ScanFinding{
					PatternID: "broken_symlink", Severity: "medium", Category: "traversal",
					File: relSlash, Description: "broken or circular symlink",
				})
				return nil
			}
			if !underDir(pluginDir, target) {
				findings = append(findings, ScanFinding{
					PatternID: "symlink_escape", Severity: "critical", Category: "traversal",
					File: relSlash, Description: "symlink points outside the plugin directory",
				})
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		totalSize += info.Size()
		if info.Size() > int64(maxPluginSingleFileKB)*1024 {
			findings = append(findings, ScanFinding{
				PatternID: "oversized_file", Severity: "medium", Category: "structural",
				File: relSlash, Description: fmt.Sprintf("file is %dKB (limit: %dKB)", info.Size()/1024, maxPluginSingleFileKB),
			})
		}
		ext := strings.ToLower(filepath.Ext(path))
		if suspiciousBinaryExt[ext] {
			findings = append(findings, ScanFinding{
				PatternID: "binary_file", Severity: "high", Category: "structural",
				File: relSlash, Description: fmt.Sprintf("binary/executable file (%s) bundled in plugin (cannot be scanned)", ext),
			})
		}
		// Loose bytecode outside __pycache__ (excluded above): catalog rule 17.
		if ext == ".pyc" || ext == ".pyo" {
			findings = append(findings, ScanFinding{
				PatternID: "bytecode_file", Severity: "high", Category: "structural",
				File: relSlash, Description: "committed Python bytecode runs in place of the scanned source (catalog rule 17)",
			})
		}
		return nil
	})

	if fileCount > maxPluginFileCount {
		findings = append(findings, ScanFinding{
			PatternID: "too_many_files", Severity: "medium", Category: "structural",
			File: "(directory)", Description: fmt.Sprintf("plugin has %d files (limit: %d)", fileCount, maxPluginFileCount),
		})
	}
	if totalSize > int64(maxPluginTotalSizeKB)*1024 {
		findings = append(findings, ScanFinding{
			PatternID: "oversized_bundle", Severity: "medium", Category: "structural",
			File: "(directory)", Description: fmt.Sprintf("plugin is %dKB total (limit: %dKB)", totalSize/1024, maxPluginTotalSizeKB),
		})
	}

	return ScanResult{Verdict: determineVerdict(findings), Findings: findings}
}

func securityScanSummary(findings []ScanFinding) string {
	// P12c: report pattern ids only — never match text, paths, or secret-shaped snippets.
	var ids []string
	seen := map[string]bool{}
	for _, f := range findings {
		if f.Severity != "critical" && f.Severity != "high" {
			continue
		}
		if f.PatternID == "" || seen[f.PatternID] {
			continue
		}
		seen[f.PatternID] = true
		ids = append(ids, f.PatternID)
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return "no findings"
	}
	return strings.Join(ids, ", ")
}

// checkSecurityScan is official _check_security_scan over structure + RE2-safe
// content-threat subset. Summaries use pattern ids only (never match/path/secrets).
func checkSecurityScan(report *ValidationReport, pluginDir string) {
	result := ScanPlugin(pluginDir)
	flagged := make([]ScanFinding, 0)
	for _, f := range result.Findings {
		if f.Severity == "critical" || f.Severity == "high" {
			flagged = append(flagged, f)
		}
	}
	summary := securityScanSummary(flagged)
	if result.Verdict == "dangerous" {
		report.add("security scan", false, "dangerous: "+summary)
		return
	}
	report.add("security scan", true, result.Verdict)
	if result.Verdict == "caution" {
		report.warn("security scan caution: " + summary)
	}
}
