package slash

import (
	"encoding/json"
	"strings"

	_ "embed"
)

//go:embed slash_commands.json
var slashCommandsJSON []byte

// CommandDef is one official COMMAND_REGISTRY entry (English source typography).
// Gate is official gateway_config_gate (config dotpath; JSON null → nil). A truthy
// config value at that path overrides cli_only for gateway surfaces.
type CommandDef struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	Aliases     []string `json:"aliases"`
	ArgsHint    string   `json:"args_hint"`
	CLIOnly     bool     `json:"cli_only"`
	GatewayOnly bool     `json:"gateway_only"`
	Gate        *string  `json:"gate"` // official gateway_config_gate; nil = None
}

var (
	registry []CommandDef
	lookup   map[string]*CommandDef
)

func init() {
	if err := json.Unmarshal(slashCommandsJSON, &registry); err != nil {
		panic("slash: registry json: " + err.Error())
	}
	lookup = map[string]*CommandDef{}
	for i := range registry {
		cmd := &registry[i]
		lookup[NormalizeName(cmd.Name)] = cmd
		for _, a := range cmd.Aliases {
			lookup[NormalizeName(a)] = cmd
		}
	}
}

// Registry is the official 90-command list in registry order.
func Registry() []CommandDef { return registry }

// NormalizeName is official normalize_command_name: no slash, lower, "_" → "-".
func NormalizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimPrefix(name, "/")
	return strings.ReplaceAll(strings.ToLower(name), "_", "-")
}

// Resolve returns the registry entry for a name or alias, or nil.
func Resolve(name string) *CommandDef {
	return lookup[NormalizeName(name)]
}

// LooksLikeSlashCommand is official _looks_like_slash_command: "/help" yes, "/Users/x" no.
func LooksLikeSlashCommand(text string) bool {
	if text == "" || !strings.HasPrefix(text, "/") {
		return false
	}
	word := strings.Fields(text)[0]
	return !strings.Contains(word[1:], "/")
}

func slashArgs(cmd string) string {
	parts := strings.SplitN(strings.TrimSpace(cmd), " ", 2)
	if len(parts) < 2 {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

func firstWord(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// PrefixNames is official COMMANDS keys: "/name" and "/alias" excluding gateway_only.
func PrefixNames() []string {
	var out []string
	for _, cmd := range registry {
		if cmd.GatewayOnly {
			continue
		}
		out = append(out, "/"+cmd.Name)
		for _, a := range cmd.Aliases {
			out = append(out, "/"+a)
		}
	}
	return out
}

// RetiredReplacement is official RETIRED_COMMANDS (normalized name → replacement invocation).
var RetiredReplacement = map[string]string{
	"set-home": "sethome", "platform": "platforms", "gateway": "platforms",
	"snapshot": "backup snapshot", "snap": "backup snapshot",
	"export": "backup export", "import": "backup import",
	"sessions": "resume", "session": "resume", "switch": "resume",
	"reload-mcp": "reload mcp", "reload-skills": "reload skills",
	"focus": "verbose focus", "battery": "statusbar battery",
	"indicator": "statusbar indicator", "egress": "status",
	"codex-runtime": "model --runtime", "hatch": "pet hatch",
	"generate-pet": "pet hatch", "subgoal": "goal add",
	"commands": "help", "topup": "billing topup",
	"subscription": "billing upgrade", "upgrade": "billing upgrade",
	"heartbeat": "loop … --later --forever", "hb": "loop … --later --forever",
	"proactive": "loop",
}

func retiredNotice(name string) string {
	repl, ok := RetiredReplacement[NormalizeName(name)]
	if !ok {
		return ""
	}
	return "`/" + NormalizeName(name) + "` is now `/" + repl + "`."
}

// Session help sub-groups (official HELP_SESSION_SUBGROUPS).
var helpSessionSubgroups = []struct {
	Title string
	Names []string
}{
	{"Context", []string{"compress", "compact", "context", "ctx", "status"}},
	{"Background & Automation", []string{"bg", "btw", "agents", "tasks", "queue", "q", "steer", "s", "goal", "refine", "loop", "moa", "journey", "learning", "memory-graph"}},
}
