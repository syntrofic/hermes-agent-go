package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// PlanInstall is profile_distribution.plan_install.
func PlanInstall(source, workdir string, overrideName *string) (InstallPlan, error) {
	staged, provenance, err := stageSource(source, workdir)
	if err != nil {
		return InstallPlan{}, err
	}
	if err := rejectDistributionSymlinks(staged); err != nil {
		return InstallPlan{}, err
	}
	mfPtr, err := ReadManifest(staged)
	if err != nil {
		return InstallPlan{}, err
	}
	if mfPtr == nil {
		return InstallPlan{}, distErrf(
			"No %s found at the distribution root — this source is not a Hermes distribution.",
			ManifestFilename,
		)
	}
	mf := *mfPtr
	if err := CheckHermesRequires(mf.HermesRequires, currentHermesVersion()); err != nil {
		return InstallPlan{}, err
	}
	name := mf.Name
	if overrideName != nil && *overrideName != "" {
		name = *overrideName
	}
	canon, err := home.CanonValid(name)
	if err != nil {
		return InstallPlan{}, err
	}
	if canon == "default" {
		return InstallPlan{}, distErr(
			"Cannot install a distribution as 'default' — that is the built-in " +
				"root profile (~/.hermes).  Pass --name <name> to install under a new profile.",
		)
	}
	mf.Name = canon
	mf.Source = provenance
	mf.InstalledAt = time.Now().UTC().Format("2006-01-02T15:04:05+00:00")
	// Official uses isoformat(timespec="seconds") with timezone offset; RFC3339 is fine for parity of presence.
	target := profileDir(canon)
	st, err := os.Stat(target)
	existing := err == nil && st.IsDir()
	return InstallPlan{
		Manifest:        mf,
		StagedDir:       staged,
		Provenance:      provenance,
		TargetDir:       target,
		Existing:        existing,
		PreservesConfig: existing,
		HasCron:         hasCronJobs(staged),
	}, nil
}

func bootstrapUserDirs(target string) error {
	for _, d := range tables.ProfileDirs {
		if err := os.MkdirAll(filepath.Join(target, d), 0o755); err != nil {
			return err
		}
	}
	return nil
}

// InstallDistribution is profile_distribution.install_distribution.
func InstallDistribution(source string, name *string, force, createAlias bool) (InstallPlan, error) {
	tmp, err := os.MkdirTemp("", "hermes_dist_install_*")
	if err != nil {
		return InstallPlan{}, err
	}
	defer os.RemoveAll(tmp)

	plan, err := PlanInstall(source, tmp, name)
	if err != nil {
		return InstallPlan{}, err
	}
	if plan.Existing && !force {
		return InstallPlan{}, distErrf(
			"Profile '%s' already exists at %s. Use `hermes profile update` to upgrade in place, or pass --force to overwrite.",
			plan.Manifest.Name, plan.TargetDir,
		)
	}
	clearNamedProfileDeleted(plan.TargetDir)
	if err := bootstrapUserDirs(plan.TargetDir); err != nil {
		return InstallPlan{}, err
	}
	if err := copyDistPayload(plan.StagedDir, plan.TargetDir, plan.Manifest, false); err != nil {
		return InstallPlan{}, err
	}
	if createAlias && checkAliasCollision(plan.Manifest.Name) == "" {
		_, _, _ = createWrapperScript(plan.Manifest.Name, plan.Manifest.Name)
	}
	return plan, nil
}

// UpdateDistribution is profile_distribution.update_distribution.
func UpdateDistribution(profileName string, forceConfig bool) (InstallPlan, error) {
	canon, target, err := existingProfile(profileName)
	if err != nil {
		return InstallPlan{}, err
	}
	existing, err := ReadManifest(target)
	if err != nil {
		return InstallPlan{}, err
	}
	if existing == nil {
		return InstallPlan{}, distErrf(
			"Profile '%s' is not a distribution (no %s). Only profiles installed via `hermes profile install` can be updated.",
			canon, ManifestFilename,
		)
	}
	if existing.Source == "" {
		return InstallPlan{}, distErrf(
			"Profile '%s' has no recorded source.  Re-install with `hermes profile install <source> --name %s --force`.",
			canon, canon,
		)
	}
	tmp, err := os.MkdirTemp("", "hermes_dist_update_*")
	if err != nil {
		return InstallPlan{}, err
	}
	defer os.RemoveAll(tmp)

	override := canon
	plan, err := PlanInstall(existing.Source, tmp, &override)
	if err != nil {
		return InstallPlan{}, err
	}
	plan.PreservesConfig = !forceConfig
	if err := copyDistPayload(plan.StagedDir, plan.TargetDir, plan.Manifest, plan.PreservesConfig); err != nil {
		return InstallPlan{}, err
	}
	return plan, nil
}

func existingProfile(profileName string) (canon, dir string, err error) {
	canon, err = home.CanonValid(profileName)
	if err != nil {
		return "", "", err
	}
	dir = profileDir(canon)
	st, e := os.Stat(dir)
	if e != nil || !st.IsDir() {
		return "", "", distErr(fmt.Sprintf(
			"No profile named '%s'. See your profiles with: hermes profile list", canon))
	}
	return canon, dir, nil
}

// DescribeDistribution is profile_distribution.describe_distribution.
func DescribeDistribution(profileName string) (map[string]any, error) {
	_, dir, err := existingProfile(profileName)
	if err != nil {
		return nil, err
	}
	mf, err := ReadManifest(dir)
	if err != nil {
		return nil, err
	}
	if mf == nil {
		return map[string]any{}, nil
	}
	return mf.ToDict().M, nil
}
