package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// QuarantineBundle writes bundle files under skills/.hub/quarantine/<tmp>/<name>/.
func QuarantineBundle(b *SkillBundle) (string, error) {
	EnsureHubDirs()
	name, err := ValidateSkillName(b.Name)
	if err != nil {
		return "", err
	}
	qroot := QuarantineDir()
	if isSymlink(qroot) {
		return "", fmt.Errorf("Unsafe quarantine directory: %s", qroot)
	}
	staging, err := os.MkdirTemp(qroot, name+"-")
	if err != nil {
		return "", err
	}
	dest := filepath.Join(staging, name)
	if err := os.Mkdir(dest, 0o755); err != nil {
		os.RemoveAll(staging)
		return "", err
	}
	for rel, content := range b.Files {
		safe, err := NormalizeBundlePath(rel, "bundle file path", true)
		if err != nil {
			os.RemoveAll(staging)
			return "", err
		}
		fp := filepath.Join(append([]string{dest}, strings.Split(safe, "/")...)...)
		if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
			os.RemoveAll(staging)
			return "", err
		}
		if err := os.WriteFile(fp, []byte(content), 0o644); err != nil {
			os.RemoveAll(staging)
			return "", err
		}
	}
	return dest, nil
}

// DiscardQuarantine removes the staging dir around a quarantined skill path.
func DiscardQuarantine(qPath string) {
	root := PyResolve(QuarantineDir())
	staging := PyResolve(filepath.Dir(qPath))
	if staging != root && strings.HasPrefix(staging, root+string(os.PathSeparator)) {
		os.RemoveAll(staging)
		return
	}
	os.RemoveAll(qPath)
}

// InstallFromQuarantine moves a scanned quarantine tree into skills/.
func InstallFromQuarantine(qPath, skillName, category string, bundle *SkillBundle, scan SkillScanResult, prov map[string]any) (string, error) {
	safeName, err := ValidateSkillName(skillName)
	if err != nil {
		return "", err
	}
	safeCat := ""
	if category != "" {
		safeCat, err = NormalizeBundlePath(category, "install parent path", true)
		if err != nil {
			return "", err
		}
	}
	qResolved := PyResolve(qPath)
	if !strings.HasPrefix(qResolved, PyResolve(QuarantineDir())+string(os.PathSeparator)) {
		return "", fmt.Errorf("Unsafe quarantine path: %s", qPath)
	}
	installRel := safeName
	if safeCat != "" {
		installRel = safeCat + "/" + safeName
	}
	installDir, err := ResolveLockInstallPath(installRel, safeName)
	if err != nil {
		return "", err
	}
	if exists(installDir) {
		os.RemoveAll(installDir)
	}
	os.MkdirAll(filepath.Dir(installDir), 0o755)
	if err := os.Rename(qPath, installDir); err != nil {
		return "", err
	}
	parent := filepath.Dir(qPath)
	if PyResolve(parent) != PyResolve(QuarantineDir()) {
		_ = os.Remove(parent)
	}
	hash := ContentHash(installDir)
	var files []string
	for k := range bundle.Files {
		files = append(files, k)
	}
	sort.Strings(files)
	if err := NewLockFile().RecordInstall(safeName, bundle.Source, bundle.Identifier, bundle.TrustLevel,
		scan.Verdict, hash, installRel, files, bundle.Metadata, prov); err != nil {
		return "", err
	}
	AppendAuditLog("INSTALL", safeName, bundle.Source, bundle.TrustLevel, scan.Verdict, hash)
	return installDir, nil
}

// RecordInstall is HubLockFile.record_install.
func (l LockFile) RecordInstall(name, source, identifier, trust, verdict, hash, installPath string, files []string, metadata, prov map[string]any) error {
	safeName, err := ValidateSkillName(name)
	if err != nil {
		return err
	}
	safePath, err := NormalizeLockInstallPath(installPath, safeName)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00")
	entry := pyval.NewMap()
	entry.Set("source", source)
	entry.Set("identifier", identifier)
	entry.Set("trust_level", trust)
	entry.Set("scan_verdict", verdict)
	entry.Set("content_hash", hash)
	entry.Set("install_path", safePath)
	fl := make([]any, len(files))
	for i, f := range files {
		fl[i] = f
	}
	entry.Set("files", fl)
	meta := pyval.NewMap()
	for k, v := range metadata {
		meta.Set(k, v)
	}
	entry.Set("metadata", meta)
	pm := pyval.NewMap()
	for k, v := range prov {
		pm.Set(k, v)
	}
	entry.Set("scan_provenance", pm)
	entry.Set("installed_at", now)
	entry.Set("updated_at", now)
	return l.Record(safeName, entry)
}

// SourceURLForBundle is official source_url_for_bundle.
func SourceURLForBundle(b *SkillBundle) string {
	if b == nil {
		return ""
	}
	if u, ok := b.Metadata["source_url"].(string); ok && u != "" {
		return u
	}
	return b.Identifier
}

// BuildScanProvenance builds the install scan provenance dict.
func BuildScanProvenance(r SkillScanResult, bundleHash, sourceURL string, fresh bool) map[string]any {
	seen := map[string]bool{}
	var ruleStrs []string
	for _, f := range r.Findings {
		if !seen[f.PatternID] {
			seen[f.PatternID] = true
			ruleStrs = append(ruleStrs, f.PatternID)
		}
	}
	sort.Strings(ruleStrs)
	rules := make([]any, len(ruleStrs))
	for i, s := range ruleStrs {
		rules[i] = s
	}
	return map[string]any{
		"bundle_hash": bundleHash, "scanner_version": ScannerVersion, "source": r.Source,
		"source_url": sourceURL, "trust_level": r.TrustLevel, "verdict": r.Verdict,
		"findings": []any{}, "rules": rules, "scanned_at": r.ScannedAt, "summary": r.Summary, "fresh": fresh,
	}
}

// BundleContentHash is official bundle_content_hash.
func BundleContentHash(b *SkillBundle) string {
	h := sha256.New()
	var keys []string
	for k := range b.Files {
		keys = append(keys, strings.ReplaceAll(k, "\\", "/"))
	}
	sort.Strings(keys)
	norm := map[string]string{}
	for k, v := range b.Files {
		norm[strings.ReplaceAll(k, "\\", "/")] = v
	}
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(norm[k]))
	}
	sum := h.Sum(nil)
	return "sha256:" + hex.EncodeToString(sum)[:16]
}
