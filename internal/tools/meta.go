package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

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

// SkillsList returns the local and enabled plugin catalog for this profile.
func SkillsList(args map[string]any, envs ...Env) string {
	opts := skills.DefaultScanOpts()
	if len(envs) > 0 {
		opts = scanOptsFromEnv(envs[0])
	}
	opts = skills.LoadOptsFromConfig(opts)
	if err := os.MkdirAll(filepath.Join(opts.HermesHome, "skills"), 0755); err != nil {
		return skillFail(err.Error(), nil)
	}
	rows := skills.ListEntries(opts)
	if len(rows) == 0 {
		return officialJSON(map[string]any{"success": true, "skills": []any{}, "categories": []string{}, "message": "No skills found in skills/ directory."})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.CategoryName() != b.CategoryName() {
			return a.CategoryName() < b.CategoryName()
		}
		return a.Name < b.Name
	})
	cat := argString(args, "category", "")
	items, categories := []skills.ListEntry{}, []string{}
	for _, row := range rows {
		name := row.CategoryName()
		if cat != "" && name != cat {
			continue
		}
		items = append(items, row)
		if name != "" && (len(categories) == 0 || categories[len(categories)-1] != name) {
			categories = append(categories, name)
		}
	}
	return officialJSON(map[string]any{"success": true, "skills": items, "categories": categories, "count": len(items), "hint": "Use skill_view(name) to see full content, tags, and linked files"})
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
