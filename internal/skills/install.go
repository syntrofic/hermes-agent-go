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
	return defaultHub().QuarantineBundle(b)
}
func (h ProfileHub) QuarantineBundle(b *SkillBundle) (string, error) {
	if err := h.Ensure(); err != nil {
		return "", err
	}
	name, err := ValidateSkillName(b.Name)
	if err != nil {
		return "", err
	}
	qroot := h.QuarantineDir()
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
	defaultHub().DiscardQuarantine(qPath)
}
func (h ProfileHub) DiscardQuarantine(qPath string) {
	root := PyResolve(h.QuarantineDir())
	staging := PyResolve(filepath.Dir(qPath))
	if staging != root && strings.HasPrefix(staging, root+string(os.PathSeparator)) {
		os.RemoveAll(staging)
		return
	}
	if filepath.Dir(PyResolve(qPath)) == root && PyResolve(qPath) != root {
		_ = os.RemoveAll(qPath)
	}
}

// InstallFromQuarantine moves a scanned quarantine tree into skills/.
func InstallFromQuarantine(qPath, skillName, category string, bundle *SkillBundle, scan SkillScanResult, prov map[string]any) (string, error) {
	return defaultHub().InstallFromQuarantine(qPath, skillName, category, bundle, scan, prov)
}
func (h ProfileHub) InstallFromQuarantine(qPath, skillName, category string, bundle *SkillBundle, scan SkillScanResult, prov map[string]any) (string, error) {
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
	if !strings.HasPrefix(qResolved, PyResolve(h.QuarantineDir())+string(os.PathSeparator)) {
		return "", fmt.Errorf("Unsafe quarantine path: %s", qPath)
	}
	installRel := safeName
	if safeCat != "" {
		installRel = safeCat + "/" + safeName
	}
	installDir, err := h.ResolveLockInstallPath(installRel, safeName)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(strings.Split(installRel, "/")[0], ".hub") {
		return "", fmt.Errorf("Unsafe install path: %s", installRel)
	}
	if err := os.MkdirAll(filepath.Dir(installDir), 0755); err != nil {
		return "", err
	}
	if hash, ok := prov["bundle_hash"].(string); ok && hash != "" {
		if digest, valid := scanDigest(qPath); !valid || hash != "sha256:"+digest {
			return "", fmt.Errorf("skill contents changed after scanning")
		}
	}
	// Leave the old installation recoverable through both the final rename
	// and the lockfile write. A failed reinstall must not delete a user's work.
	backup := ""
	if exists(installDir) {
		backup, err = os.MkdirTemp(filepath.Dir(installDir), ".skill-backup-")
		if err != nil {
			return "", err
		}
		if err := os.Rename(installDir, filepath.Join(backup, "previous")); err != nil {
			_ = os.Remove(backup)
			return "", err
		}
	}
	restore := func(cause error) error {
		if backup != "" {
			if err := os.Rename(filepath.Join(backup, "previous"), installDir); err != nil {
				return fmt.Errorf("%w; prior installation retained in %s: %v", cause, backup, err)
			}
			_ = os.Remove(backup)
		}
		return cause
	}
	if err := os.Rename(qPath, installDir); err != nil {
		return "", restore(err)
	}
	hash := ContentHash(installDir)
	var files []string
	for k := range bundle.Files {
		files = append(files, k)
	}
	sort.Strings(files)
	if err := h.Lock().RecordInstall(safeName, bundle.Source, bundle.Identifier, bundle.TrustLevel,
		scan.Verdict, hash, installRel, files, bundle.Metadata, prov); err != nil {
		if moveErr := os.Rename(installDir, qPath); moveErr != nil {
			return "", fmt.Errorf("%w; cannot return replacement to quarantine: %v (backup: %s)", err, moveErr, backup)
		}
		return "", restore(err)
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	if parent := filepath.Dir(qPath); PyResolve(parent) != PyResolve(h.QuarantineDir()) {
		_ = os.Remove(parent)
	}
	h.AppendAuditLog("INSTALL", safeName, bundle.Source, bundle.TrustLevel, scan.Verdict, hash)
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
	for _, key := range []string{"source_url", "url"} {
		if u, ok := b.Metadata[key].(string); ok && u != "" {
			return u
		}
	}
	if b.Source == "github" {
		parts := strings.SplitN(b.Identifier, "/", 3)
		if len(parts) >= 2 {
			base := "https://github.com/" + parts[0] + "/" + parts[1]
			if len(parts) == 3 {
				base += "/tree/main/" + parts[2]
			}
			return base
		}
	}
	return b.Identifier
}

// BuildScanProvenance builds the install scan provenance dict.
func BuildScanProvenance(r SkillScanResult, bundleHash, sourceURL string, fresh bool) map[string]any {
	seen := map[string]bool{}
	var ruleStrs []string
	findings := make([]any, len(r.Findings))
	for i, f := range r.Findings {
		row := pyval.NewMap()
		row.Set("pattern_id", f.PatternID)
		row.Set("severity", f.Severity)
		row.Set("category", f.Category)
		row.Set("file", f.File)
		row.Set("line", int64(f.Line))
		row.Set("match", f.Match)
		row.Set("description", f.Description)
		findings[i] = row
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
		"findings": findings, "rules": rules, "scanned_at": r.ScannedAt, "summary": r.Summary, "fresh": fresh,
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

// InstalledSkillHash verifies a locked path before hashing the installed tree.
func InstalledSkillHash(entry LockEntry) (string, bool) {
	path, err := ResolveLockInstallPath(entry.M.M["install_path"], entry.Name)
	if err != nil {
		return "", false
	}
	digest, ok := scanDigest(path)
	if !ok {
		return "", false
	}
	return "sha256:" + digest[:16], true
}

// ScanBlockMessage renders the shared CLI and gateway install refusal.
func ScanBlockMessage(r SkillScanResult, identifier string) string {
	count := "high-risk patterns"
	if len(r.Findings) > 0 {
		count = fmt.Sprintf("%d high-risk pattern(s)", len(r.Findings))
	}
	policy := "Re-run with --force to install anyway."
	if r.Verdict == "dangerous" && (r.TrustLevel == "community" || r.TrustLevel == "trusted") {
		policy = "Hermes never installs unverified skills with high-risk findings, even with --force."
	}
	return fmt.Sprintf("the security scan found %s in '%s' (listed above). %s Review the findings or ask the author to fix them; to read the skill without installing, run `hermes skills inspect %s`.", count, identifier, policy, identifier)
}
