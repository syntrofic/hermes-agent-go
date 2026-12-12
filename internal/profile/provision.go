package profile

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

// Provision is official provision_profile: Create then post-steps (skills, defaults, alias, credentials).
// CREATE_REFUSALS from Create propagate; later steps append to Warnings and never undo the create.
func Provision(req Request) (Result, error) {
	path, err := Create(req)
	if err != nil {
		return Result{}, err
	}
	res := Result{
		Path: path,
		Mirrored: map[string]any{
			"env": false, "auth": false, "model_inherited": false, "voice": false,
		},
	}
	step := func(label string, fn func() error) {
		if err := fn(); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %v", label, err))
		}
	}

	if req.Fresh() {
		problems := []string{}
		seeded, seedErr := seedProfileSkills(path, req.Quiet, &problems)
		if seedErr != nil {
			res.Warnings = append(res.Warnings, "bundled skills: "+seedErr.Error())
		} else {
			res.SkillsSeeded = seeded
		}
		if req.Quiet {
			for _, line := range problems {
				line = strings.TrimSpace(strings.TrimPrefix(line, "⚠ "))
				if line != "" {
					res.Warnings = append(res.Warnings, line)
				}
			}
		}
		step("default plugins", func() error {
			code, payload := EnsureDefaultsFn(context.Background(), EnsureOptions{
				Homes:   []string{path},
				Timeout: ProfileCreateEnsureTimeout,
				Say:     nil,
			})
			switch code {
			case EnsureExitTimeout:
				res.Warnings = append(res.Warnings, fmt.Sprintf(
					"default plugins: timed out after %ds; continuing in background", int(ProfileCreateEnsureTimeout.Seconds())))
			case EnsureExitOwed:
				owed := strings.Join(payload.Owed, ", ")
				if owed == "" {
					owed = "unknown"
				}
				res.Warnings = append(res.Warnings,
					fmt.Sprintf("default plugins: could not install (%s); will retry on next start", owed))
			}
			return nil
		})
	}
	if req.Alias {
		step("alias wrapper", func() error {
			ap, col, aerr := writeAlias(req.Name)
			if aerr != nil {
				return aerr
			}
			res.AliasPath, res.AliasCollision = ap, col
			return nil
		})
	}
	if req.MirrorCredentials {
		var authHome string
		step("logins source", func() error {
			if !req.Fresh() {
				src, err := resolveCloneSource(req.CloneFrom)
				if err != nil {
					authHome = loginsHome(nil)
					return nil
				}
				authHome = loginsHome(&src)
			} else {
				authHome = loginsHome(nil)
			}
			return nil
		})
		shareAuth := req.ShareAuth || authHome == ""
		if authHome == "" {
			authHome = defaultRoot()
		}
		var kept []string
		step("launch credentials", func() error {
			kept = mirrorLaunchCredentials(path, res.Mirrored, shareAuth, req.CloneChannels, authHome)
			return nil
		})
		if len(kept) > 0 && !samePath(authHome, defaultRoot()) {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"subscription logins not carried over (%s): the profile uses the default profile's; run `hermes -p %s auth add <provider>` to sign it in separately",
				strings.Join(kept, ", "), req.Name))
		}
	}
	if req.Model != "" && req.Provider != "" {
		if err := modelpicker.WriteProfileModel(path, req.Provider, req.Model, hermesHome(), ""); err != nil {
			res.ModelError = err.Error()
		} else {
			res.ModelSet = true
		}
	} else if req.MirrorCredentials {
		step("model inherit", func() error {
			res.Mirrored["model_inherited"] = inheritLaunchModel(path)
			return nil
		})
	}
	if res.Mirrored["auth"] != true {
		if !exists(filepath.Join(path, "auth.json")) {
			res.Mirrored["auth"] = "shared"
		} else if res.Mirrored["auth"] != true {
			res.Mirrored["auth"] = false
		}
	}
	return res, nil
}

func seedProfileSkills(profileDir string, quiet bool, problems *[]string) (map[string]any, error) {
	var say func(string)
	if !quiet {
		say = func(line string) { fmt.Println(line) }
	}
	res := skills.SyncSkillsAt(profileDir, say)
	_ = problems
	m := map[string]any{
		"copied":          append([]string(nil), res.Copied...),
		"updated":         append([]string(nil), res.Updated...),
		"skipped":         res.Skipped,
		"user_modified":   append([]string(nil), res.UserModified...),
		"cleaned":         append([]string(nil), res.Cleaned...),
		"suppressed":      append([]string(nil), res.Suppressed...),
		"relocated":       append([]string(nil), res.Relocated...),
		"total_bundled":   res.TotalBundled,
		"skipped_opt_out": res.SkippedOptOut,
	}
	return m, nil
}

func loginsHome(home *string) string {
	h := hermesHome()
	if home != nil {
		h = *home
	}
	if exists(filepath.Join(h, "auth.json")) {
		return h
	}
	return defaultRoot()
}

func samePath(a, b string) bool {
	aa, _ := filepath.Abs(a)
	bb, _ := filepath.Abs(b)
	return aa == bb
}

func isRoot(h string) bool { return samePath(h, defaultRoot()) }

// mirrorLaunchCredentials copies launch .env / auth.json into the new profile.
func mirrorLaunchCredentials(path string, mirrored map[string]any, shareAuth, cloneChannels bool, authHome string) []string {
	launchHome := hermesHome()
	shareAuth = shareAuth && isRoot(authHome)
	mirrored["env"] = mirrorSecret(path, launchHome, ".env", envOverStub)
	if mirrored["env"] == true && !cloneChannels {
		_ = stripChannelEnvFile(filepath.Join(path, ".env"), newChannelIndex(launchHome))
	}
	kept := []string{}
	if !shareAuth {
		mirrored["auth"] = mirrorSecret(path, authHome, "auth.json", func(src, dst string) bool {
			return !exists(dst)
		})
	}
	return kept
}

func mirrorSecret(path, launchHome, name string, wanted func(src, dst string) bool) bool {
	src, dst := filepath.Join(launchHome, name), filepath.Join(path, name)
	st, err := os.Stat(src)
	if err != nil || !st.Mode().IsRegular() || !wanted(src, dst) {
		return false
	}
	if err := copyFile(src, dst); err != nil {
		return false
	}
	_ = os.Chmod(dst, 0o600)
	return true
}

func envOverStub(src, dst string) bool {
	return len(envValues(src)) > 0 && len(envValues(dst)) == 0
}

// inheritLaunchModel copies the launch model when the destination has no explicit pin.
// Returns false when seed_model already wrote the block (common fresh-create path).
func inheritLaunchModel(path string) bool {
	cfgPath := filepath.Join(path, "config.yaml")
	dst := readYAMLMap(cfgPath)
	if modelPinned(dst) {
		return false
	}
	src := readYAMLMap(filepath.Join(hermesHome(), "config.yaml"))
	seed := launchModelSeed(src)
	if seed == nil || len(seed.Keys) == 0 {
		return false
	}
	if !exists(cfgPath) {
		_ = atomicWriteYAMLFresh(cfgPath, seed)
		_ = os.Chmod(cfgPath, 0o600)
		return true
	}
	// Merge model into existing config without wiping other keys.
	if dst == nil {
		dst = pyval.NewMap()
	}
	mv, _ := seed.Get("model")
	dst.Set("model", mv)
	_ = atomicReplaceYAML(cfgPath, dst)
	return true
}

func modelPinned(cfg *pyval.Map) bool {
	if cfg == nil {
		return false
	}
	m, ok := cfg.Get("model")
	if !ok {
		return false
	}
	mm, ok := m.(*pyval.Map)
	if !ok {
		return false
	}
	p, _ := mm.Get("provider")
	d, _ := mm.Get("default")
	ps, _ := p.(string)
	ds, _ := d.(string)
	return strings.TrimSpace(ps) != "" && strings.TrimSpace(ds) != ""
}
