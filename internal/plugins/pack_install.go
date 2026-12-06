package plugins

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
)

// PackInstallResult is official PackInstallResult.
type PackInstallResult struct {
	Display       string
	OK            bool
	Error         string
	InstalledName string
}

// PackInstallOptions are install_pack_plugins knobs beyond force.
type PackInstallOptions struct {
	Force       bool
	Interactive bool
	AskYes      func(prompt string) bool // capability consent (and future env prompts)
}

// InstallPackPlugins is official install_pack_plugins: fan out to pinned
// InstallFromGit calls, enable, per-plugin capability consent, then config seed.
// log is optional progress (Installing… / ✓ / ✗ / consent / seed); nil discards.
func InstallPackPlugins(ctx context.Context, home string, pack *PluginPack, resolved []ResolvedPackPlugin, opts PackInstallOptions, log io.Writer) []PackInstallResult {
	if log == nil {
		log = io.Discard
	}
	if pack == nil {
		return nil
	}
	var results []PackInstallResult
	fail := func(display, errText string) {
		results = append(results, PackInstallResult{Display: display, OK: false, Error: errText})
		fmt.Fprintf(log, "✗ %s: %s\n", display, errText)
	}
	for _, rp := range resolved {
		display := rp.Entry.Display()
		if rp.Identifier == "" {
			errText := rp.ResolveError
			if errText == "" {
				errText = "unresolved"
			}
			fail(display, errText)
			continue
		}
		ref := rp.Entry.Ref
		fmt.Fprintf(log, "Installing %s @ %s...\n", display, shortRef12(ref))
		enable := true
		res, err := InstallFromGit(ctx, home, rp.Identifier, InstallOptions{
			Force:  opts.Force,
			Enable: &enable,
			Ref:    ref,
		})
		if err != nil {
			fail(display, err.Error())
			continue
		}
		installed := res.InstalledName
		if installed == "" {
			installed = filepath.Base(rp.Identifier)
		}

		declared := DeclaredCapabilitiesFor(home, installed)
		if len(declared) > 0 {
			_, _ = RunCapabilityConsent(home, installed, declared, "install", CapabilityConsentOptions{
				Interactive: opts.Interactive,
				AskYes:      opts.AskYes,
			}, log)
		}

		seed := pack.Config[installed]
		if seed == nil && rp.Entry.Name != "" && rp.Entry.Name != installed {
			seed = pack.Config[rp.Entry.Name]
		}
		if seed != nil {
			if err := SeedPluginConfig(home, installed, seed, log); err != nil {
				fmt.Fprintf(log, "Warning: %s\n", err.Error())
			}
		}

		fmt.Fprintf(log, "✓ %s installed as %s.\n", display, installed)
		results = append(results, PackInstallResult{
			Display: display, OK: true, InstalledName: installed,
		})
	}
	return results
}

func shortRef12(ref string) string {
	if len(ref) > 12 {
		return ref[:12]
	}
	return ref
}
