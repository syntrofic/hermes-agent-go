// Package tools loads official v0.23.6 tool function schemas.
//
// Default oneshot tools[] come from chat_request_oneshot.json (the live CLI
// capture). prompt_surface/tools/*.json is the snapshot catalog used by the
// 9 prompt surfaces; delegate_task and tool_search differ between the two
// (deferred-catalog wording / control actions). OpenAITools prefers the
// oneshot capture when a name is present there.
package tools

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

//go:embed schemas/*.json
var schemaFS embed.FS

//go:embed oneshot_tools.json
var oneshotToolsJSON []byte

// DefaultOneshotNames is the tool list in chat_request_oneshot.json (core CLI set, tool_* last).
var DefaultOneshotNames = []string{
	"browser_exec", "delegate_task", "execute_code", "memory", "patch", "read_file",
	"search_files", "skill_manage", "skill_view", "skills_list", "terminal",
	"vision_analyze", "web_extract", "web_search", "write_file",
	"tool_search", "tool_describe", "tool_call",
}

// OpenAITool is one tools[] entry: {"type":"function","function":{...}}.
type OpenAITool struct {
	Type     string         `json:"type"`
	Function map[string]any `json:"function"`
}

var oneshotByName = map[string]OpenAITool{}

func init() {
	var tools []OpenAITool
	if err := json.Unmarshal(oneshotToolsJSON, &tools); err != nil {
		panic("oneshot tool schemas: " + err.Error())
	}
	for _, t := range tools {
		name, _ := t.Function["name"].(string)
		if name != "" {
			oneshotByName[name] = t
		}
	}
}

// RegistryFunction returns the unmodified registry schema, before the CLI
// or the selected provider specializes it for a prompt.
func RegistryFunction(name string) (map[string]any, error) {
	if name == "" || strings.ContainsAny(name, "./") || strings.HasPrefix(name, "tool_") {
		return nil, fmt.Errorf("unknown registry tool %q", name)
	}
	if _, err := fs.Stat(schemaFS, "schemas/"+name+".registry.json"); err == nil {
		return LoadFunction(name + ".registry")
	}
	return LoadFunction(name)
}

// LoadFunction prefers prompt_surface snapshots and falls back to registry definitions.
func LoadFunction(name string) (map[string]any, error) {
	b, err := schemaFS.ReadFile("schemas/" + name + ".json")
	if err != nil {
		return nil, fmt.Errorf("unknown tool schema %s: %w", name, err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// OpenAITools builds the tools[] array in the given name order.
// Names present in the oneshot capture use that schema; others use the snapshot catalog.
func OpenAITools(names []string) ([]OpenAITool, error) {
	out := make([]OpenAITool, 0, len(names))
	for _, n := range names {
		if t, ok := oneshotByName[n]; ok {
			out = append(out, t)
			continue
		}
		fn, err := LoadFunction(n)
		if err != nil {
			return nil, err
		}
		if n == "discord" || n == "discord_admin" {
			if discordBotToken(Env{}) != "" {
				dynamic, ok := discordDynamicSchema(n == "discord_admin", Env{})
				if !ok {
					continue
				}
				fn = dynamic
			}
		}
		if n == "text_to_speech" {
			speechSchema(fn, Env{})
		}
		out = append(out, OpenAITool{Type: "function", Function: fn})
	}
	return out, nil
}

// Names lists tool names once, excluding the per-surface variants.
func Names() []string {
	var names []string
	_ = fs.WalkDir(schemaFS, "schemas", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
			return err
		}
		base := strings.TrimSuffix(strings.TrimPrefix(path, "schemas/"), ".json")
		if !strings.Contains(base, ".") {
			names = append(names, base)
		}
		return nil
	})
	sort.Strings(names)
	return names
}
