package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Distribution constants (hermes_cli.profile_distribution).
const (
	ManifestFilename    = "distribution.yaml"
	EnvTemplateFilename = ".env.template"
	EnvExampleFilename  = ".env.EXAMPLE"
	DistSwapDir         = ".hermes-dist-swap"
)

// DefaultDistOwned is DEFAULT_DIST_OWNED.
var DefaultDistOwned = []string{"SOUL.md", "config.yaml", "mcp.json", "skills", "cron", ManifestFilename}

// DistributionError is profile_distribution.DistributionError.
type DistributionError struct{ Msg string }

func (e *DistributionError) Error() string { return e.Msg }

func distErr(msg string) error { return &DistributionError{Msg: msg} }

func distErrf(format string, args ...any) error {
	return &DistributionError{Msg: fmt.Sprintf(format, args...)}
}

// EnvRequirement is profile_distribution.EnvRequirement.
type EnvRequirement struct {
	Name        string
	Description string
	Required    bool
	Default     *string
}

// DistributionManifest is profile_distribution.DistributionManifest.
type DistributionManifest struct {
	Name              string
	Version           string
	Description       string
	Author            string
	License           string
	HermesRequires    string
	EnvRequires       []EnvRequirement
	DistributionOwned []string
	Source            string
	InstalledAt       string
}

// InstallPlan is profile_distribution.InstallPlan.
type InstallPlan struct {
	Manifest        DistributionManifest
	StagedDir       string
	Provenance      string
	TargetDir       string
	Existing        bool
	PreservesConfig bool
	HasCron         bool
}

func envReqFromAny(data any) (EnvRequirement, error) {
	m, ok := data.(*pyval.Map)
	if !ok {
		if mm, ok2 := data.(map[string]any); ok2 {
			m = pyval.NewMap()
			for k, v := range mm {
				m.Set(k, v)
			}
		} else {
			return EnvRequirement{}, distErrf("env_requires entry must be a mapping, got %T", data)
		}
	}
	name := strings.TrimSpace(distStr(m, "name", ""))
	if name == "" {
		return EnvRequirement{}, distErr("env_requires entry missing 'name'")
	}
	req := true
	if v, ok := m.Get("required"); ok && v != nil {
		switch t := v.(type) {
		case bool:
			req = t
		case string:
			req = t != "" && t != "false" && t != "False" && t != "0"
		}
	}
	er := EnvRequirement{
		Name:        name,
		Description: distStr(m, "description", ""),
		Required:    req,
	}
	if v, ok := m.Get("default"); ok && v != nil {
		s := pyval.Str(v)
		er.Default = &s
	}
	return er, nil
}

func distStr(m *pyval.Map, key, def string) string {
	if m == nil {
		return def
	}
	v, ok := m.Get(key)
	if !ok || v == nil {
		return def
	}
	s := pyval.Str(v)
	if s == "" {
		return def
	}
	return s
}

// ManifestFromDict is DistributionManifest.from_dict.
func ManifestFromDict(data any) (DistributionManifest, error) {
	var m *pyval.Map
	switch d := data.(type) {
	case *pyval.Map:
		m = d
	case map[string]any:
		m = pyval.NewMap()
		for k, v := range d {
			m.Set(k, v)
		}
	case nil:
		m = pyval.NewMap()
	default:
		return DistributionManifest{}, distErrf("distribution.yaml must be a mapping, got %T", data)
	}
	name := strings.TrimSpace(distStr(m, "name", ""))
	if name == "" {
		return DistributionManifest{}, distErr("distribution.yaml missing 'name'")
	}
	mf := DistributionManifest{
		Name:           name,
		Version:        distStr(m, "version", "0.0.0"),
		Description:    distStr(m, "description", ""),
		Author:         distStr(m, "author", ""),
		License:        distStr(m, "license", ""),
		HermesRequires: distStr(m, "hermes_requires", ""),
		Source:         distStr(m, "source", ""),
		InstalledAt:    distStr(m, "installed_at", ""),
	}
	if v, ok := m.Get("env_requires"); ok && v != nil {
		list, ok := v.([]any)
		if !ok {
			return DistributionManifest{}, distErr("env_requires must be a list")
		}
		for _, item := range list {
			er, err := envReqFromAny(item)
			if err != nil {
				return DistributionManifest{}, err
			}
			mf.EnvRequires = append(mf.EnvRequires, er)
		}
	}
	if v, ok := m.Get("distribution_owned"); ok && v != nil {
		list, ok := v.([]any)
		if !ok {
			return DistributionManifest{}, distErr("distribution_owned must be a list")
		}
		for _, item := range list {
			mf.DistributionOwned = append(mf.DistributionOwned, pyval.Str(item))
		}
	}
	return mf, nil
}

// ToDict is DistributionManifest.to_dict (insertion order via pyval.Map).
func (mf DistributionManifest) ToDict() *pyval.Map {
	out := pyval.NewMap()
	out.Set("name", mf.Name)
	out.Set("version", mf.Version)
	if mf.Description != "" {
		out.Set("description", mf.Description)
	}
	if mf.Author != "" {
		out.Set("author", mf.Author)
	}
	if mf.License != "" {
		out.Set("license", mf.License)
	}
	if mf.HermesRequires != "" {
		out.Set("hermes_requires", mf.HermesRequires)
	}
	if len(mf.EnvRequires) > 0 {
		var ers []any
		for _, er := range mf.EnvRequires {
			em := pyval.NewMap()
			em.Set("name", er.Name)
			if er.Description != "" {
				em.Set("description", er.Description)
			}
			em.Set("required", er.Required)
			if er.Default != nil {
				em.Set("default", *er.Default)
			}
			ers = append(ers, em)
		}
		out.Set("env_requires", ers)
	}
	if len(mf.DistributionOwned) > 0 {
		var owned []any
		for _, p := range mf.DistributionOwned {
			owned = append(owned, p)
		}
		out.Set("distribution_owned", owned)
	}
	if mf.Source != "" {
		out.Set("source", mf.Source)
	}
	if mf.InstalledAt != "" {
		out.Set("installed_at", mf.InstalledAt)
	}
	return out
}

// ReadManifest is profile_distribution.read_manifest.
func ReadManifest(profileDir string) (*DistributionManifest, error) {
	mfPath := filepath.Join(profileDir, ManifestFilename)
	st, err := os.Stat(mfPath)
	if err != nil || st.IsDir() {
		return nil, nil
	}
	raw, err := os.ReadFile(mfPath)
	if err != nil {
		return nil, distErrf("Failed to parse %s: %v", mfPath, err)
	}
	raw = []byte(strings.TrimPrefix(string(raw), "\ufeff"))
	v, err := pyval.FromYAML(raw)
	if err != nil {
		return nil, distErrf("Failed to parse %s: %v", mfPath, err)
	}
	mf, err := ManifestFromDict(v)
	if err != nil {
		return nil, err
	}
	return &mf, nil
}

// WriteManifest is profile_distribution.write_manifest (atomic, create_mode 0o644).
func WriteManifest(profileDir string, mf DistributionManifest) (string, error) {
	mfPath := filepath.Join(profileDir, ManifestFilename)
	body := pyval.YAMLDump(mf.ToDict())
	perm := os.FileMode(0o644)
	if st, err := os.Stat(mfPath); err == nil {
		perm = st.Mode().Perm()
	}
	tmp := mfPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), perm); err != nil {
		return "", err
	}
	_ = os.Chmod(tmp, perm)
	if err := os.Rename(tmp, mfPath); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return mfPath, nil
}

func envTemplateFromManifest(mf DistributionManifest) string {
	lines := []string{
		"# Environment variables required by this Hermes distribution.",
		"# Copy to `.env` and fill in your own values before running.",
		"",
	}
	for _, req := range mf.EnvRequires {
		if req.Description != "" {
			lines = append(lines, "# "+req.Description)
		}
		def := ""
		if req.Default != nil {
			def = *req.Default
		}
		if req.Required {
			lines = append(lines, "# (required)", req.Name+"="+def, "")
		} else {
			lines = append(lines, "# (optional)", "# "+req.Name+"="+def, "")
		}
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}
