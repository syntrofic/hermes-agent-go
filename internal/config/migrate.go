package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Migrate renders and applies `hermes config migrate` (non-TTY / EOF declines prompts).
// stdin is used for yes/no prompts; a nil or EOF reader is treated as "n".
func Migrate(stdin io.Reader, interactive bool) (string, error) {
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	path := home.ConfigPath()
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(Color("🔄 Checking configuration for updates...", ColorCyan, ColorBold))
	b.WriteString("\n\n")

	current, latest, err := CheckVersions(path)
	if err != nil {
		return "", err
	}
	missingEnv := missingEnvVars(false)
	missingConfig := MissingConfigFields()

	if len(missingEnv) == 0 && len(missingConfig) == 0 && current >= latest {
		b.WriteString(Color("✓ Configuration is up to date!", ColorGreen))
		b.WriteString("\n\n")
		return b.String(), nil
	}

	if current < latest {
		fmt.Fprintf(&b, "  Config version: %d → %d\n", current, latest)
	}

	if len(missingConfig) > 0 {
		fmt.Fprintf(&b, "\n  %d new config option(s) will be added with defaults\n", len(missingConfig))
	}

	var required, optional []EnvVar
	for _, ev := range missingEnv {
		if ev.Required {
			required = append(required, ev)
		} else if !ev.Advanced {
			optional = append(optional, ev)
		}
	}
	if len(required) > 0 {
		fmt.Fprintf(&b, "\n  ⚠️  %d required API key(s) missing:\n", len(required))
		for _, ev := range required {
			fmt.Fprintf(&b, "     • %s\n", ev.Name)
		}
	}
	if len(optional) > 0 {
		fmt.Fprintf(&b, "\n  ℹ️  %d optional API key(s) not configured:\n", len(optional))
		for _, ev := range optional {
			fmt.Fprintf(&b, "     • %s%s\n", ev.Name, toolsSuffix(ev.Tools, " (enables: {})"))
		}
	}

	b.WriteByte('\n')

	// migrate_config body (supported subset: stamp + offer new optional keys; no 56-step ladder)
	stamp, latest2, found, present, err := VersionStamp(path)
	if err != nil {
		return "", err
	}
	_ = latest2
	currentVer := 0
	hasExplicit := false
	if found && present {
		currentVer = stamp
		hasExplicit = true
	} else if !found {
		// missing file reads as latest; stamp_missing_config only writes if AGENT_BROWSER_* present.
		currentVer = latest
	}

	floorRefused := hasExplicit && currentVer < SupportFloorVersion && currentVer < latest
	newer := hasExplicit && currentVer > latest
	var warnings []string
	if floorRefused || newer {
		var msg string
		if newer {
			msg = newerStampMessage(currentVer)
		} else {
			msg = supportFloorMessage()
		}
		warnings = append(warnings, msg)
		fmt.Fprintf(&b, "  ⚠ %s\n", msg)
	}

	stampTo := latest
	if floorRefused || newer {
		stampTo = currentVer // do not rewrite
	}
	if !newer && !floorRefused && currentVer < stampTo {
		fmt.Fprintf(&b, "Config version: %d → %d\n", currentVer, stampTo)
	}

	if interactive && !newer && !floorRefused {
		offerNewOptionalEnvVars(&b, stdin, currentVer, latest)
	}

	if !newer && !floorRefused && currentVer < stampTo && found {
		if err := stampConfigVersion(path, stampTo); err != nil {
			return "", err
		}
	}

	b.WriteByte('\n')
	if len(warnings) > 0 {
		b.WriteByte('\n')
		for _, w := range warnings {
			b.WriteString(Color("  ⚠️  "+w, ColorYellow))
			b.WriteByte('\n')
		}
	}
	b.WriteByte('\n')
	return b.String(), nil
}

func missingEnvVars(requiredOnly bool) []EnvVar {
	var out []EnvVar
	if !requiredOnly {
		for _, ev := range OptionalEnvVars() {
			if _, ok := GetEnvValue(ev.Name); !ok {
				out = append(out, ev)
			}
		}
	}
	return out
}

func offerNewOptionalEnvVars(b *strings.Builder, stdin io.Reader, currentVer, latestVer int) {
	loadEnvTables()
	seen := map[string]bool{}
	var names []string
	for v := currentVer + 1; v <= latestVer; v++ {
		for _, name := range varsByVer[v] {
			if seen[name] {
				continue
			}
			seen[name] = true
			if _, ok := GetEnvValue(name); ok {
				continue
			}
			if _, ok := optionalBy[name]; !ok {
				continue
			}
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return
	}
	fmt.Fprintf(b, "\n  %d new optional key(s) in this update:\n", len(names))
	for _, name := range names {
		ev := optionalBy[name]
		fmt.Fprintf(b, "    • %s — %s\n", name, ev.Description)
	}
	b.WriteByte('\n')
	prompt := "  Configure new keys? [y/N]: "
	b.WriteString(prompt)
	if !askYesNo(stdin) {
		// EOF leaves the prompt without a trailing newline, then the "Set later" line
		// is printed on the same visual line (Python input() + print()).
		b.WriteString("  Set later with: hermes config set <key> <value>\n")
	}
}

func askYesNo(stdin io.Reader) bool {
	sc := bufio.NewScanner(stdin)
	if !sc.Scan() {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(sc.Text()))
	return ans == "y" || ans == "yes"
}

func stampConfigVersion(path string, ver int) error {
	src, err := readFileOrEmpty(path)
	if err != nil {
		return err
	}
	src, err = YAMLSet(src, "_config_version", ver)
	if err != nil {
		return err
	}
	return WriteUserConfig(path, src)
}

func newerStampMessage(stamp int) string {
	return fmt.Sprintf("config.yaml is at version %d, written by a newer Hermes (this build knows up to %d). No migration runs on it, so this build does not rewrite settings the newer one wrote. Update Hermes to migrate it.", stamp, LatestVersion())
}

func supportFloorMessage() string {
	disp := displayHermesHome()
	return fmt.Sprintf("This config predates version %d (~2 years old) and can no longer be auto-migrated. Back up %s/config.yaml and run `hermes setup` to regenerate, or manually set _config_version: %d after reviewing the changelog.", SupportFloorVersion, disp, SupportFloorVersion)
}

func displayHermesHome() string {
	h := home.Dir()
	userHome, err := os.UserHomeDir()
	if err != nil || userHome == "" {
		return h
	}
	if h == userHome {
		return "~"
	}
	pref := strings.TrimRight(userHome, "/") + "/"
	if strings.HasPrefix(h, pref) {
		return "~/" + strings.TrimPrefix(h, pref)
	}
	return h
}
