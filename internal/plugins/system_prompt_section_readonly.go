package plugins

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// StreamHoldingHook is official STREAM_HOLDING_HOOK.
const StreamHoldingHook = "transform_llm_output"

// System prompt section budget constants (plugins_dispatch).
const (
	DefaultSystemPromptSectionMaxChars = 4000
	MaxSystemPromptSectionChars        = 4000
	MaxSystemPromptSections            = 32
	MaxSystemPromptSectionsTotalChars  = 8000
)

// SystemPromptSectionPositions mirrors SYSTEM_PROMPT_SECTION_POSITIONS.
var SystemPromptSectionPositions = map[string]struct{}{
	"after_memory": {},
}

const (
	systemPromptSectionHeadingPrefix = "## Plugin Context: "
	PluginSectionsStart              = "<!-- hermes-plugin-sections:start -->"
	PluginSectionsEnd                = "<!-- hermes-plugin-sections:end -->"
)

var systemPromptSectionIDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

// IsValidSystemPromptSectionID is official is_valid_system_prompt_section_id.
func IsValidSystemPromptSectionID(value any) bool {
	s, ok := value.(string)
	return ok && systemPromptSectionIDRE.MatchString(s)
}

// IsValidSystemPromptSectionPosition reports whether position is allowlisted.
func IsValidSystemPromptSectionPosition(position string) bool {
	_, ok := SystemPromptSectionPositions[position]
	return ok
}

// FormatSystemPromptSection is official format_system_prompt_section.
func FormatSystemPromptSection(sectionID, content string) string {
	return fmt.Sprintf("%s%s\n<!-- hermes-plugin-section-chars:%d -->\n\n%s",
		systemPromptSectionHeadingPrefix, sectionID, len(content), content)
}

// PromptSection is a fixture section for container framing (id + content only).
type PromptSection struct {
	ID      string
	Content string
	Plugin  string
}

// FormatSystemPromptSections is official format_system_prompt_sections.
func FormatSystemPromptSections(sections []PromptSection) string {
	if len(sections) == 0 {
		return ""
	}
	blocks := make([]string, 0, len(sections))
	for _, s := range sections {
		blocks = append(blocks, FormatSystemPromptSection(s.ID, s.Content))
	}
	return PluginSectionsStart + "\n" + strings.Join(blocks, "\n\n") + "\n" + PluginSectionsEnd
}

// SectionCountBudgetWarning is the section-count skip typography.
func SectionCountBudgetWarning(sectionID string) string {
	return fmt.Sprintf(
		"Plugin system prompt section %s exceeded the section-count budget (%d) and was skipped",
		sectionID, MaxSystemPromptSections)
}

// SectionAggregateBudgetWarning is the aggregate char-budget skip typography.
func SectionAggregateBudgetWarning(sectionID, plugin string) string {
	return fmt.Sprintf(
		"Plugin system prompt section %s (%s) exceeded the aggregate session budget (%d chars) and was skipped",
		sectionID, plugin, MaxSystemPromptSectionsTotalChars)
}

// SelectPromptSectionsWithinBudget applies count + aggregate char budgets over
// fixture sections sorted by id (same order as render_system_prompt_sections).
// Does not evaluate callables or talk to a manager. Returns kept sections and
// warning lines for skipped ones.
func SelectPromptSectionsWithinBudget(sections []PromptSection) (kept []PromptSection, warnings []string) {
	sorted := append([]PromptSection{}, sections...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	totalChars := len(PluginSectionsStart) + len(PluginSectionsEnd) + 2
	for _, s := range sorted {
		if len(kept) >= MaxSystemPromptSections {
			warnings = append(warnings, SectionCountBudgetWarning(s.ID))
			continue
		}
		renderedChars := len(FormatSystemPromptSection(s.ID, s.Content))
		if len(kept) > 0 {
			renderedChars += 2
		}
		if totalChars+renderedChars > MaxSystemPromptSectionsTotalChars {
			warnings = append(warnings, SectionAggregateBudgetWarning(s.ID, s.Plugin))
			continue
		}
		kept = append(kept, s)
		totalChars += renderedChars
	}
	return kept, warnings
}

// IsStreamHoldingHook reports whether hookName is STREAM_HOLDING_HOOK.
func IsStreamHoldingHook(hookName string) bool {
	return hookName == StreamHoldingHook
}

// HoldsStreamFromRegistrations is holds_stream over fixture registrations:
// true when any active handle is kind hook/transform with key STREAM_HOLDING_HOOK
// and HoldStream set. No live manager / discovery.
func HoldsStreamFromRegistrations(regs []*PluginRegistration) bool {
	for _, r := range regs {
		if r == nil || !r.Active() {
			continue
		}
		if r.HoldStream && r.Key == StreamHoldingHook {
			return true
		}
	}
	return false
}
