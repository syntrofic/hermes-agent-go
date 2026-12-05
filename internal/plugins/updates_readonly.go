package plugins

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// pyQuote approximates Python !r for ASCII-safe strings (single quotes).
func pyQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\\', '\'':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// HTTPSUpdateURL is official https_update_url: https:// only (no fetch).
func HTTPSUpdateURL(url any) (string, error) {
	text := ""
	if url != nil {
		text = strings.TrimSpace(fmt.Sprint(url))
	}
	if s, ok := url.(string); ok {
		text = strings.TrimSpace(s)
	}
	if !strings.HasPrefix(strings.ToLower(text), "https://") {
		return "", fmt.Errorf("update_url must be an https:// URL, got %s", pyQuote(text))
	}
	return text, nil
}

// ParseFeedYML is official parse_feed_yml over fixture text (no network).
func ParseFeedYML(text string) (map[string]any, error) {
	var data any
	if err := yaml.Unmarshal([]byte(text), &data); err != nil {
		return nil, fmt.Errorf("invalid feed YAML: %v", err)
	}
	if data == nil || !isMap(data) {
		return nil, fmt.Errorf("feed must be a YAML mapping")
	}
	root := asStringKeyedMap(data)
	version, _ := root["version"].(string)
	if strings.TrimSpace(version) == "" {
		return nil, fmt.Errorf("feed missing 'version'")
	}
	out := map[string]any{"version": strings.TrimSpace(version)}
	for _, key := range []string{"min_hermes", "notes_url"} {
		if v, ok := root[key].(string); ok && strings.TrimSpace(v) != "" {
			out[key] = strings.TrimSpace(v)
		}
	}
	if artifacts, ok := root["artifacts"]; ok && artifacts != nil {
		if isMap(artifacts) {
			am := asStringKeyedMap(artifacts)
			if git, has := am["git"]; has && git != nil {
				if _, ok := git.(string); !ok {
					return nil, fmt.Errorf("feed artifacts.git must be a string")
				}
			}
			cleaned := map[string]any{}
			for k, v := range am {
				if s, ok := v.(string); ok {
					cleaned[k] = s
				}
			}
			out["artifacts"] = cleaned
		}
	}
	return out, nil
}

// SelfClonedNextStep is official _self_cloned_next_step typography.
// linked=true when the install is a symlink/junction (fixture flag; no WinAPI).
func SelfClonedNextStep(realpath string, linked bool) string {
	if linked {
		return fmt.Sprintf("linked to %s; pull updates in that checkout", realpath)
	}
	return "self-cloned; run `hermes plugins adopt` first"
}

// UpdateURLMismatchReason is the needs_trusting typography for update_url drift.
func UpdateURLMismatchReason(saved, claimed string) string {
	return fmt.Sprintf("update_url mismatch: saved %s, manifest declares %s; run `hermes plugins trust-update-url` after review",
		pyQuote(saved), pyQuote(claimed))
}

// HeldForNewerHermes is official held_for_newer_hermes with explicit running version.
func HeldForNewerHermes(minHermes, runningVersion string) string {
	minHermes = strings.TrimSpace(minHermes)
	if minHermes == "" {
		return ""
	}
	if RequiresHermesError(minHermes, runningVersion) == "" {
		return ""
	}
	return fmt.Sprintf("needs Hermes %s; this is %s", minHermes, runningVersion)
}

// VersionIsNewer is a packaging.Version-lite: compare via versionTuple.
// Returns known=false when either side is unparseable (official: unknown, not an update).
func VersionIsNewer(latest, current string) (newer, known bool) {
	a, oka := versionTuple(latest)
	b, okb := versionTuple(current)
	if !oka || !okb {
		return false, false
	}
	return cmpTuple(a, b) > 0, true
}
