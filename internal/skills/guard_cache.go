package skills

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ScanSourceForInstall derives builtin trust from the adapter that supplied the
// bytes. A registry entry can choose its own source and identifier fields.
func ScanSourceForInstall(bundle *SkillBundle, meta *SkillMeta, identifier string, adapter SkillSource) (string, string) {
	switch adapter.(type) {
	case OfficialSource, *OfficialSource:
		repo, _ := bundle.Metadata["upstream_repo"].(string)
		if bundle.TrustLevel == "builtin" && repo == "" {
			return "official", ""
		}
		if repo == "" {
			repo = "community"
		}
		trust := bundle.TrustLevel
		if trust != "trusted" && trust != "community" {
			trust = "trusted"
		}
		return repo, trust
	}
	fallback := ""
	if adapter != nil {
		fallback = adapter.SourceID()
	}
	if meta != nil && meta.Identifier != "" {
		identifier = meta.Identifier
	}
	if bundle.Identifier != "" {
		identifier = bundle.Identifier
	}
	return UntrustedScanSource(identifier, fallback), ""
}

// Cache only plain files from a confined tree. Skip the cache for links,
// executable bits or unreadable files because a content hash cannot describe
// their structural findings.
func scanDigest(path string) (string, bool) {
	st, err := os.Lstat(path)
	if err != nil {
		return "", false
	}
	dir := path
	var files []string
	if !st.IsDir() {
		if !st.Mode().IsRegular() {
			return "", false
		}
		dir = filepath.Dir(path)
		files = append(files, filepath.Base(path))
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", false
	}
	defer root.Close()
	if st.IsDir() {
		if err := fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				return fs.ErrInvalid
			}
			files = append(files, rel)
			return nil
		}); err != nil {
			return "", false
		}
		sort.Strings(files)
	}
	h := sha256.New()
	for _, rel := range files {
		f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return "", false
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 != 0 {
			f.Close()
			return "", false
		}
		if st.IsDir() {
			io.WriteString(h, rel)
			h.Write([]byte{0})
		}
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return "", false
		}
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

type guardAttestation struct {
	Hash      string    `json:"bundle_hash"`
	Version   string    `json:"scanner_version"`
	Source    string    `json:"source"`
	URL       string    `json:"source_url"`
	Trust     string    `json:"trust_level"`
	Verdict   string    `json:"verdict"`
	Findings  []Finding `json:"findings"`
	Rules     []string  `json:"rules"`
	ScannedAt string    `json:"scanned_at"`
	Summary   string    `json:"summary"`
}

func readScanCache(root *os.Root, file, name, hash, source, url, trust string) (SkillScanResult, bool) {
	var result SkillScanResult
	info, err := root.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return result, false
	}
	f, err := root.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return result, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16<<20))
	if err != nil {
		return result, false
	}
	var c guardAttestation
	if json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &c) != nil ||
		c.Hash != hash || c.Version != ScannerVersion || c.Source != source || c.URL != url || c.Trust != trust ||
		c.Findings == nil || c.Rules == nil || c.Verdict != determineVerdict(c.Findings) ||
		c.Summary != buildSummary(name, c.Verdict, c.Findings) {
		return result, false
	}
	if _, err := time.Parse(time.RFC3339Nano, c.ScannedAt); err != nil {
		return result, false
	}
	ids := make(map[string]bool)
	for _, f := range c.Findings {
		if _, ok := severityOrder[f.Severity]; !ok || f.PatternID == "" || f.PatternID == "scanner_error" || f.File == "" || f.Line < 0 {
			return result, false
		}
		ids[f.PatternID] = true
	}
	for _, id := range c.Rules {
		if !ids[id] {
			return result, false
		}
		delete(ids, id)
	}
	if len(ids) > 0 {
		return result, false
	}
	result = SkillScanResult{SkillName: name, Source: source, TrustLevel: trust, Verdict: c.Verdict,
		Findings: c.Findings, ScannedAt: c.ScannedAt, Summary: c.Summary}
	return result, true
}

func writeScanCache(root *os.Root, file string, prov map[string]any) {
	if st, err := root.Lstat(file); err == nil && !st.Mode().IsRegular() {
		return
	}
	ordered := pyval.NewMap()
	for _, key := range []string{"bundle_hash", "scanner_version", "source", "source_url", "trust_level", "verdict", "findings", "rules", "scanned_at", "summary", "fresh"} {
		ordered.Set(key, prov[key])
	}
	tmp := ".scan-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return
	}
	defer root.Remove(tmp)
	_, err = io.WriteString(f, PyJSONIndent(ordered, 2, true)+"\n")
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = root.Rename(tmp, file)
	}
}

// ScanSkillCached returns the scan and its install attestation. Cache failures
// never prevent a fresh scan. The URL, source and digest identify the file,
// while the active scanner version and trust level are rechecked on every hit.
func ScanSkillCached(path, source, sourceURL, cacheDir, trust string) (SkillScanResult, map[string]any) {
	if trust == "" {
		trust = ResolveTrustLevel(source)
	}
	if cacheDir == "" {
		cacheDir = filepath.Join(filepath.Dir(path), ".scan-cache")
	}
	digest, cacheable := scanDigest(path)
	hash := ""
	if cacheable {
		hash = "sha256:" + digest
	}
	identity := sha256.Sum256([]byte(source + "\x00" + sourceURL))
	file := digest + "-" + hex.EncodeToString(identity[:8]) + ".json"
	var root *os.Root
	if cacheable && os.MkdirAll(cacheDir, 0700) == nil {
		if st, err := os.Lstat(cacheDir); err == nil && st.IsDir() {
			root, _ = os.OpenRoot(cacheDir)
		}
	}
	if root != nil {
		defer root.Close()
		if r, ok := readScanCache(root, file, filepath.Base(path), hash, source, sourceURL, trust); ok {
			return r, BuildScanProvenance(r, hash, sourceURL, false)
		}
	}
	result := ScanSkill(path, source, trust)
	prov := BuildScanProvenance(result, hash, sourceURL, true)
	for _, f := range result.Findings {
		if f.PatternID == "scanner_error" {
			return result, prov
		}
	}
	if root != nil {
		writeScanCache(root, file, prov)
	}
	return result, prov
}
