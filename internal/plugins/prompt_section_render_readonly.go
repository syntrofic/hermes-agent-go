package plugins

import (
	"fmt"
	"strings"
)

// AdmitPromptSectionText is the validation half of _render_prompt_section_text
// over an already-resolved value (no callable exec). Returns (text, warning, ok).
// Empty/whitespace-only → ok=false with no warning (official silent skip).
func AdmitPromptSectionText(sectionID, plugin string, value any, maxChars int) (text, warning string, ok bool) {
	switch v := value.(type) {
	case string:
		text = strings.TrimSpace(v)
	default:
		typeName := "None"
		if value != nil {
			typeName = fmt.Sprintf("%T", value)
			// Match Python type(value).__name__ for common cases.
			switch value.(type) {
			case int, int32, int64:
				typeName = "int"
			case float32, float64:
				typeName = "float"
			case bool:
				typeName = "bool"
			case map[string]any:
				typeName = "dict"
			case []any:
				typeName = "list"
			default:
				typeName = fmt.Sprintf("%T", value)
				if i := strings.LastIndex(typeName, "."); i >= 0 {
					typeName = typeName[i+1:]
				}
			}
		}
		return "", PromptSectionSkipWarning(sectionID, plugin,
			fmt.Sprintf("returned %s, not str; skipped", typeName)), false
	}
	if text == "" {
		return "", "", false
	}
	if strings.Contains(text, PluginSectionsStart) || strings.Contains(text, PluginSectionsEnd) {
		return "", PromptSectionSkipWarning(sectionID, plugin,
			"contained a reserved persistence marker and was skipped"), false
	}
	if maxChars > 0 && len(text) > maxChars {
		return "", PromptSectionSkipWarning(sectionID, plugin,
			fmt.Sprintf("exceeded max_chars (%d > %d) and was skipped", len(text), maxChars)), false
	}
	return text, "", true
}

// PromptSectionSkipWarning builds "Plugin system prompt section %s (%s) " + detail.
func PromptSectionSkipWarning(sectionID, plugin, detail string) string {
	return fmt.Sprintf("Plugin system prompt section %s (%s) %s", sectionID, plugin, detail)
}

// PromptSectionRaisedSkipWarning is the exception skip typography.
func PromptSectionRaisedSkipWarning(sectionID, plugin, errText string) string {
	return PromptSectionSkipWarning(sectionID, plugin,
		fmt.Sprintf("raised and was skipped: %s", errText))
}
