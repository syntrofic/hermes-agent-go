package config

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Check renders `hermes config check` (colors follow UseColor()) for the current HERMES_HOME.
func Check() (string, error) {
	path := home.ConfigPath()
	current, latest, err := CheckVersions(path)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(Color("📋 Configuration Status", ColorCyan, ColorBold))
	b.WriteString("\n\n")
	if current >= latest {
		fmt.Fprintf(&b, "  Config version: %d ✓\n", current)
	} else {
		b.WriteString(Color(fmt.Sprintf("  Config version: %d → %d (update available)", current, latest), ColorYellow))
		b.WriteByte('\n')
	}

	b.WriteByte('\n')
	b.WriteString(Color("  Required:", ColorBold))
	b.WriteByte('\n')

	b.WriteByte('\n')
	b.WriteString(Color("  Optional:", ColorBold))
	b.WriteByte('\n')
	for _, ev := range OptionalEnvVars() {
		if _, ok := GetEnvValue(ev.Name); ok {
			fmt.Fprintf(&b, "    ✓ %s\n", ev.Name)
			continue
		}
		line := "    ○ " + ev.Name + toolsSuffix(ev.Tools, " → {}")
		b.WriteString(Color(line, ColorDim))
		b.WriteByte('\n')
	}

	missing := MissingConfigFields()
	if len(missing) > 0 {
		b.WriteByte('\n')
		b.WriteString(Color(fmt.Sprintf("  %d new config option(s) available", len(missing)), ColorYellow))
		b.WriteString("\n    Run 'hermes config migrate' to add them\n")
	}
	b.WriteByte('\n')
	return b.String(), nil
}

// MissingConfigFields is get_missing_config_fields (merged config vs DEFAULT_CONFIG).
func MissingConfigFields() []string {
	cfg, err := Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return nil
	}
	var missing []string
	collectMissing(Defaults(), cfg, "", &missing)
	return missing
}

func collectMissing(def, cur any, prefix string, missing *[]string) {
	dm, ok := def.(*pyval.Map)
	if !ok {
		return
	}
	cm, _ := cur.(*pyval.Map)
	for _, key := range dm.Keys {
		if strings.HasPrefix(key, "_") {
			continue
		}
		full := key
		if prefix != "" {
			full = prefix + "." + key
		}
		if cm == nil {
			*missing = append(*missing, full)
			continue
		}
		cv, ok := cm.Get(key)
		if !ok {
			*missing = append(*missing, full)
			continue
		}
		dv := dm.M[key]
		_, defMap := dv.(*pyval.Map)
		_, curMap := cv.(*pyval.Map)
		if defMap && curMap && !skipDeepMerge(prefix, key) {
			collectMissing(dv, cv, full, missing)
		}
	}
}

func skipDeepMerge(prefix, key string) bool {
	return prefix == "moa" && key == "presets"
}
