package tools

import (
	"encoding/json"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/prompt"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

// ToolDescribe returns official function schemas for the requested names.
func ToolDescribe(args map[string]any) string {
	names := stringList(args["names"])
	if len(names) == 0 {
		return officialJSON(map[string]any{"error": "names is required"})
	}
	var out []any
	for _, n := range names {
		tools, err := OpenAITools([]string{n})
		if err != nil {
			out = append(out, map[string]any{"name": n, "error": "unknown tool: " + n})
			continue
		}
		out = append(out, tools[0].Function)
	}
	return officialJSON(map[string]any{"tools": out})
}

// ToolSearch matches queries against oneshot + snapshot tool names and descriptions.
func ToolSearch(args map[string]any, _ ...Env) string {
	queries := stringList(args["queries"])
	if len(queries) == 0 {
		if s := argString(args, "queries", ""); s != "" {
			queries = []string{s}
		}
	}
	if len(queries) == 0 {
		return officialJSON(map[string]any{"error": "queries is required"})
	}
	limit := argInt(args, "limit", 5)
	if limit < 1 {
		limit = 5
	}
	catalog := searchCatalog()
	type hit struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	results := map[string][]hit{}
	for _, q := range queries {
		words := strings.Fields(strings.ToLower(q))
		var found []hit
		for _, c := range catalog {
			hay := strings.ToLower(c.Name + " " + c.Description)
			ok := true
			for _, w := range words {
				if w != "" && !strings.Contains(hay, w) {
					ok = false
					break
				}
			}
			if ok {
				found = append(found, c)
			}
			if len(found) >= limit {
				break
			}
		}
		results[q] = found
	}
	return officialJSON(map[string]any{"results": results})
}

func searchCatalog() []struct {
	Name        string `json:"name"`
	Description string `json:"description"`
} {
	var out []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	seen := map[string]bool{}
	add := func(fn map[string]any) {
		name, _ := fn["name"].(string)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		desc, _ := fn["description"].(string)
		// first paragraph only, keep result small
		if i := strings.Index(desc, "\n"); i > 0 {
			desc = desc[:i]
		}
		out = append(out, struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}{name, desc})
	}
	for _, n := range DefaultOneshotNames {
		if t, err := OpenAITools([]string{n}); err == nil {
			add(t[0].Function)
		}
	}
	for _, n := range Names() {
		if seen[n] {
			continue
		}
		fn, err := LoadFunction(n)
		if err == nil {
			add(fn)
		}
	}
	return out
}

// SkillsList returns the live official skills index, falling back to the P4a
// snapshot only when the local skills dir and every extra search root are missing.
func SkillsList(args map[string]any) string {
	opts := skills.DefaultScanOpts()
	idx := skills.IndexForPrompt(opts)
	if idx == "" && skills.ShouldFallbackToSnapshot(opts) {
		idx = prompt.DefaultSkillsIndex()
	}
	cat := argString(args, "category", "")
	if cat != "" && !strings.Contains(strings.ToLower(idx), strings.ToLower(cat)) {
		return officialJSON(map[string]any{"skills": idx, "note": "category filter is a best-effort substring; live category metadata is deferred"})
	}
	return officialJSON(map[string]any{"skills": idx})
}

func stringList(v any) []string {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		return []string{t}
	case []any:
		var out []string
		for _, x := range t {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return t
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil
		}
		var arr []string
		if json.Unmarshal(b, &arr) == nil {
			return arr
		}
		return nil
	}
}
