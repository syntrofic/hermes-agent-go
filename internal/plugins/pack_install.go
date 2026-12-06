package plugins

import (
	"context"
	"fmt"
	"io"
)

// PackInstallResult is official PackInstallResult.
type PackInstallResult struct {
	Display       string
	OK            bool
	Error         string
	InstalledName string
}

// InstallPackPlugins is official install_pack_plugins: fan out to pinned
// InstallFromGit calls. Per-plugin capability consent / env prompts / config
// seed are not ported here (D10 / follow-up); successful installs are enabled.
// log is optional progress (Installing… / ✓ / ✗); nil discards.
func InstallPackPlugins(ctx context.Context, home string, pack *PluginPack, resolved []ResolvedPackPlugin, force bool, log io.Writer) []PackInstallResult {
	if log == nil {
		log = io.Discard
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
			Force:  force,
			Enable: &enable,
			Ref:    ref,
		})
		if err != nil {
			fail(display, err.Error())
			continue
		}
		fmt.Fprintf(log, "✓ %s installed as %s.\n", display, res.InstalledName)
		results = append(results, PackInstallResult{
			Display: display, OK: true, InstalledName: res.InstalledName,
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
