package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const usageGet = `Usage: hermes config get <key> [--json] [--raw]

Examples:
  hermes config get model
  hermes config get terminal.backend
  hermes config get skills.config --json
`
const usageSet = `Usage: hermes config set [--force] <key> <value>

Examples:
  hermes config set model anthropic/claude-sonnet-4
  hermes config set terminal.backend docker
  hermes config set OPENROUTER_API_KEY sk-or-...

  --force: skip the unknown-key notice for unrecognized keys,
           and allow a scalar to replace a whole mapping section
`
const usageUnset = `Usage: hermes config unset <key>

Examples:
  hermes config unset model
  hermes config unset terminal.backend
  hermes config unset OPENROUTER_API_KEY
`

func init() {
	Register("config", cmdConfigShow)
	Register("config show", cmdConfigShow)
	Register("config path", func(c *Ctx) int { fmt.Fprintln(c.Stdout, home.ConfigPath()); return 0 })
	Register("config env-path", func(c *Ctx) int { fmt.Fprintln(c.Stdout, home.EnvPath()); return 0 })
	Register("config get", cmdConfigGet)
	Register("config set", cmdConfigSet)
	Register("config unset", cmdConfigUnset)
	Register("config edit", cmdConfigEdit)
	Register("config check", cmdConfigCheck)
	Register("config migrate", cmdConfigMigrate)
}

func formatGetValue(v any, asJSON bool) string {
	if asJSON {
		return pyval.JSONDumps(v)
	}
	switch x := v.(type) {
	case bool:
		if x {
			return "true"
		}
		return "false"
	case nil:
		return "null"
	case *pyval.Map, []any:
		return pyval.YAMLDump(x)
	}
	return pyval.Str(v)
}

func writeCLIError(c *Ctx, err error) int {
	if e, ok := err.(*config.CLIError); ok {
		if e.Out {
			fmt.Fprint(c.Stdout, e.Msg)
			if !strings.HasSuffix(e.Msg, "\n") {
				fmt.Fprintln(c.Stdout)
			}
		} else {
			fmt.Fprint(c.Stderr, e.Msg)
			if !strings.HasSuffix(e.Msg, "\n") {
				fmt.Fprintln(c.Stderr)
			}
		}
		if e.Code == 0 {
			return 1
		}
		return e.Code
	}
	fmt.Fprintf(c.Stderr, "Error: %v\n", err)
	return 1
}

func cmdConfigGet(c *Ctx) int {
	key, _ := c.Args["key"].(string)
	asJSON, _ := c.Args["json"].(bool)
	raw, _ := c.Args["raw"].(bool)
	if key == "" {
		fmt.Fprint(c.Stdout, usageGet)
		return 1
	}
	if config.IsEnvConfigKey(key) || config.IsEnvSettingKey(key) {
		name := strings.ToUpper(key)
		if config.IsEnvConfigKey(key) {
			name = strings.ToUpper(key)
		}
		v, ok := config.GetEnvValue(name)
		if !ok && config.IsEnvSettingKey(key) && !config.IsEnvConfigKey(key) {
			// stale top-level config.yaml copy: not fully ported; treat as missing
		}
		if !ok {
			fmt.Fprintf(c.Stderr, "Config key not set: %s\n", key)
			return 1
		}
		var val any = v
		if !raw {
			cfg, _ := config.Load(home.ConfigPath())
			if cfg == nil {
				cfg = config.Defaults()
			}
			val = config.MaskForGet(key, val, cfg)
		}
		fmt.Fprintln(c.Stdout, formatGetValue(val, asJSON))
		return 0
	}
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	v, ok := config.GetNested(cfg, config.SplitKeyPath(key))
	if !ok {
		fmt.Fprintf(c.Stderr, "Config key not set: %s\n", key)
		return 1
	}
	if !raw {
		v = config.MaskForGet(key, v, cfg)
	}
	fmt.Fprintln(c.Stdout, formatGetValue(v, asJSON))
	// Phantom-key notice
	parts := config.SplitKeyPath(key)
	if config.KnownTopLevelKeys()[parts[0]] {
		known, suggestion := config.ValidateKey(key)
		if !known {
			fmt.Fprintf(c.Stderr, "⚠ '%s' is not a recognized config key — Hermes may not read it; the value printed above comes from your config file.\n", key)
			if suggestion != "" {
				fmt.Fprintf(c.Stderr, "  Did you mean: %s\n", suggestion)
			}
		}
	}
	return 0
}

func cmdConfigSet(c *Ctx) int {
	key, _ := c.Args["key"].(string)
	value, hasVal := c.Args["value"]
	force, _ := c.Args["force"].(bool)
	if key == "" || !hasVal || value == nil {
		fmt.Fprint(c.Stdout, usageSet)
		return 1
	}
	raw, ok := value.(string)
	if !ok {
		raw = fmt.Sprint(value)
	}
	res, err := config.Set(key, raw, force)
	if err != nil {
		return writeCLIError(c, err)
	}
	fmt.Fprint(c.Stdout, res.Stdout)
	return 0
}

func cmdConfigUnset(c *Ctx) int {
	key, _ := c.Args["key"].(string)
	if key == "" {
		fmt.Fprint(c.Stdout, usageUnset)
		return 1
	}
	out, err := config.Unset(key)
	if err != nil {
		return writeCLIError(c, err)
	}
	fmt.Fprint(c.Stdout, out)
	return 0
}

func cmdConfigShow(c *Ctx) int {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, config.Show(cfg))
	return 0
}

func cmdConfigEdit(c *Ctx) int {
	path := home.ConfigPath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := config.SeedConfigFile(path); err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		fmt.Fprint(c.Stdout, config.EditCreatedLine(path))
	}
	editor := config.ResolveEditor()
	if editor == "" {
		fmt.Fprint(c.Stdout, config.EditNoEditorLines(path))
		return 0
	}
	fmt.Fprint(c.Stdout, config.EditOpeningLine(path, editor))
	cmd := exec.Command(editor, path)
	stdin := c.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, os.Stdout, os.Stderr
	if c.Stdout != nil {
		cmd.Stdout = os.Stdout
	}
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	return 0
}

func cmdConfigCheck(c *Ctx) int {
	out, err := config.Check()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, out)
	return 0
}

func cmdConfigMigrate(c *Ctx) int {
	stdin := c.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	out, err := config.Migrate(stdin, true)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, out)
	return 0
}
