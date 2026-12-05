package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const coreSurface = "core"

var surfaces = map[string]bool{"core": true, "tui": true, "desktop": true}

var languageIDRE = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,8})*$`)
var localeFileRE = regexp.MustCompile(`^(?P<lang>[a-z]{2,3}(?:-[a-z0-9]{2,8})*)(?:\.(?P<surface>[a-z]+))?\.ya?ml$`)

func normalizeLanguageID(value string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(value)), "_", "-")
}

func isLanguageID(value string) bool {
	return languageIDRE.MatchString(normalizeLanguageID(value))
}

// parseProvidesLocales is official plugins_manifest.parse_provides_locales (ids only).
func parseProvidesLocales(raw any) []string {
	if raw == nil {
		return nil
	}
	var items []any
	switch v := raw.(type) {
	case string:
		items = []any{v}
	case map[string]any:
		items = []any{v}
	case []any:
		items = v
	default:
		return nil
	}
	var ids []string
	seen := map[string]bool{}
	for _, item := range items {
		var lang string
		switch e := item.(type) {
		case string:
			lang = normalizeLanguageID(e)
		case map[string]any:
			lang = normalizeLanguageID(asString(e["id"]))
		default:
			continue
		}
		if !isLanguageID(lang) || seen[lang] {
			continue
		}
		seen[lang] = true
		ids = append(ids, lang)
	}
	return ids
}

type localeHit struct {
	lang, surface, path string
}

func scanLocaleDir(pluginDir string) []localeHit {
	dir := filepath.Join(pluginDir, "locales")
	st, err := os.Lstat(dir)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var found []localeHit
	for _, de := range ents {
		name := de.Name()
		m := localeFileRE.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		info, err := de.Info()
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		abs := filepath.Join(dir, name)
		if !underDir(pluginDir, abs) {
			continue
		}
		lang := m[localeFileRE.SubexpIndex("lang")]
		surface := m[localeFileRE.SubexpIndex("surface")]
		if surface == "" {
			surface = coreSurface
		}
		if !surfaces[surface] {
			continue
		}
		found = append(found, localeHit{lang: lang, surface: surface, path: abs})
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].lang != found[j].lang {
			return found[i].lang < found[j].lang
		}
		if found[i].surface != found[j].surface {
			return found[i].surface < found[j].surface
		}
		return found[i].path < found[j].path
	})
	return found
}

func flattenLocale(node any, prefix string, out map[string]string) {
	switch v := node.(type) {
	case map[string]any:
		for k, child := range v {
			next := k
			if prefix != "" {
				next = prefix + "." + k
			}
			flattenLocale(child, next, out)
		}
	case string:
		if prefix != "" {
			out[prefix] = v
		}
	}
}

func nonTextLeaves(node any, prefix string) []string {
	switch v := node.(type) {
	case map[string]any:
		var found []string
		for k, child := range v {
			next := k
			if prefix != "" {
				next = prefix + "." + k
			}
			found = append(found, nonTextLeaves(child, next)...)
		}
		return found
	case string:
		return nil
	default:
		if prefix == "" {
			return []string{"<root>"}
		}
		return []string{prefix}
	}
}

// checkLanguagePacks is official check_language_packs (no English catalog embed:
// key-reference check skipped → same as missing export).
func checkLanguagePacks(report *ValidationReport, pluginDir string, manifest map[string]any) {
	raw, has := manifest["provides_locales"]
	if !has {
		return
	}
	declared := parseProvidesLocales(raw)
	if len(declared) == 0 {
		report.add("locales", false, "provides_locales declares no valid language id (expected e.g. pl, pt-br)")
		return
	}
	found := scanLocaleDir(pluginDir)
	byLang := map[string][]localeHit{}
	for _, h := range found {
		byLang[h.lang] = append(byLang[h.lang], h)
	}
	for _, langID := range declared {
		files := byLang[langID]
		hasCore := false
		for _, f := range files {
			if f.surface == coreSurface {
				hasCore = true
				break
			}
		}
		if !hasCore {
			report.add("locale "+langID, false,
				fmt.Sprintf("provides_locales declares '%s' but locales/%s.yaml is missing", langID, langID))
			continue
		}
		for _, f := range files {
			checkLocaleFile(report, langID, f.surface, f.path)
		}
	}
	var undeclared []string
	declSet := map[string]bool{}
	for _, d := range declared {
		declSet[d] = true
	}
	for lang := range byLang {
		if !declSet[lang] {
			undeclared = append(undeclared, lang)
		}
	}
	sort.Strings(undeclared)
	if len(undeclared) > 0 {
		report.warn("locales/ ships " + strings.Join(undeclared, ", ") +
			" not listed in provides_locales (loaded anyway; declare them so users can see the pack's languages)")
	}
}

func isYAMLMapping(v any) bool {
	switch v.(type) {
	case map[string]any, map[any]any:
		return true
	default:
		return false
	}
}

func checkLocaleFile(report *ValidationReport, langID, surface, path string) {
	label := "locale " + langID
	if surface != coreSurface {
		label = "locale " + langID + "." + surface
	}
	base := filepath.Base(path)
	data, err := os.ReadFile(path)
	if err != nil {
		report.add(label, false, base+" failed to parse: "+err.Error())
		return
	}
	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		report.add(label, false, base+" failed to parse: "+err.Error())
		return
	}
	if raw == nil {
		raw = map[string]any{}
	}
	if !isYAMLMapping(raw) {
		report.add(label, false, fmt.Sprintf("%s must be a mapping, got %T", base, raw))
		return
	}
	doc := normalizeLocaleNode(asStringKeyedMap(raw))
	if bad := nonTextLeaves(doc, ""); len(bad) > 0 {
		sort.Strings(bad)
		report.add(label, false, base+" has non-text value(s) at: "+strings.Join(bad, ", "))
		return
	}
	flat := map[string]string{}
	flattenLocale(doc, "", flat)
	// No bundled English catalog in-tree → skip key check (official when export absent).
	report.add(label, true, fmt.Sprintf("%s: %d key(s); no %s key reference available, key check skipped",
		base, len(flat), surface))
}

// normalizeLocaleNode recursively coerces nested maps to map[string]any for flatten/nonTextLeaves.
func normalizeLocaleNode(node any) any {
	switch v := node.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, child := range v {
			out[k] = normalizeLocaleNode(child)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(v))
		for k, child := range v {
			ks, ok := k.(string)
			if !ok {
				continue
			}
			out[ks] = normalizeLocaleNode(child)
		}
		return out
	default:
		return node
	}
}
