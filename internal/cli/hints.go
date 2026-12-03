package cli

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

//go:embed memory_plugins.txt
var memoryPluginsText string

var memoryPlugins = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Split(strings.TrimSpace(memoryPluginsText), "\n") {
		if n != "" {
			m[n] = true
		}
	}
	return m
}()

type leftCoreFeature struct {
	Label, Plugin, Command, CLI, OldCommand string
	OldCLI                                  []string
}

// Static table dumped from hermes_cli.left_core_migration.rows.LEFT_CORE (v0.23.6).
var leftCore = []leftCoreFeature{
	{Label: "Home Assistant", Plugin: "homeassistant"},
	{Label: "Spotify", Plugin: "spotify", CLI: "spotify"},
	{Label: "Langfuse", Plugin: "langfuse"},
	{Label: "Google Meet", Plugin: "google-meet", Command: "meet"},
	{Label: "Teams meeting pipeline", Plugin: "teams-pipeline", Command: "teams-pipeline"},
	{Label: "Hermes as an MCP server", Plugin: "mcp-serve", Command: "mcp-serve", OldCommand: "hermes mcp serve"},
	{Label: "Camofox browser backend", Plugin: "camofox"},
	{Label: "Singularity/Apptainer terminal backend", Plugin: "singularity"},
	{Label: "`hermes import-agent`", Plugin: "agent-importers", Command: "import-agent", OldCLI: []string{"claw"}},
	{Label: "GitHub Copilot", Plugin: "github-copilot"},
	{Label: "Yuanbao", Plugin: "yuanbao"},
	{Label: "DingTalk", Plugin: "dingtalk"},
	{Label: "WeCom", Plugin: "wecom"},
	{Label: "WeCom callback", Plugin: "wecom"},
	{Label: "Weixin", Plugin: "weixin"},
	{Label: "QQ Bot", Plugin: "qqbot"},
	{Label: "Feishu / Lark", Plugin: "feishu"},
}

func installCommand(plugin string) string {
	// default home / no sticky: bare command. Otherwise include -p.
	root := home.DefaultRoot()
	env := osEnvHome()
	if env == "" || env == root || filepath.Base(filepath.Dir(env)) != "profiles" {
		return "hermes plugins install " + plugin
	}
	return "hermes -p " + filepath.Base(env) + " plugins install " + plugin
}

func osEnvHome() string {
	return os.Getenv("HERMES_HOME")
}

// movedCommandHint is left_core_migration.hints.moved_command_hint, assuming the plugin is not installed
// (fresh/no-plugin home). Plugin-present branches are a later increment.
func movedCommandHint(prog, value string) string {
	for _, f := range leftCore {
		if f.OldCommand != "" && f.OldCommand == prog+" "+value {
			return f.Label + " moved out of core into the '" + f.Plugin + "' plugin: `" + f.OldCommand +
				"` is now `hermes " + f.Command + "`. Install it with: `" + installCommand(f.Plugin) + "`."
		}
	}
	var feature *leftCoreFeature
	if prog == "hermes auth" {
		for i := range leftCore {
			if leftCore[i].CLI == value {
				feature = &leftCore[i]
				break
			}
		}
	} else if prog == "hermes" {
		for i := range leftCore {
			f := &leftCore[i]
			if value != "" && (value == f.CLI || value == f.Command || contains(f.OldCLI, value)) {
				feature = f
				break
			}
		}
	}
	if feature == nil {
		return ""
	}
	install := installCommand(feature.Plugin)
	get := " Install it with: `" + install + "`."
	if prog == "hermes auth" {
		old := "hermes auth " + value
		return feature.Label + " moved out of core into the '" + feature.Plugin + "' plugin: `" + old +
			"` is now `hermes " + value + " login`." + get
	}
	label := feature.Label
	if contains(feature.OldCLI, value) {
		label = "`hermes " + value + "`"
	}
	return label + " moved out of core into the '" + feature.Plugin + "' plugin, which is not loaded." + get
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func memoryPluginInstallHint(prog, value string) string {
	if prog != "hermes" {
		return ""
	}
	if memoryPlugins[value] {
		return installCommand(value)
	}
	return ""
}
