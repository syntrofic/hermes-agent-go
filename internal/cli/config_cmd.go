package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("config path", func(c *Ctx) int { fmt.Fprintln(c.Stdout, home.ConfigPath()); return 0 })
	Register("config env-path", func(c *Ctx) int { fmt.Fprintln(c.Stdout, home.EnvPath()); return 0 })
	Register("config get", cmdConfigGet)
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

func cmdConfigGet(c *Ctx) int {
	key, _ := c.Args["key"].(string)
	asJSON, _ := c.Args["json"].(bool)
	raw, _ := c.Args["raw"].(bool)
	if key == "" {
		return notImplemented(c, "config get")
	}
	if config.IsEnvConfigKey(key) {
		return notImplemented(c, "config get (.env keys)")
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
	return 0
}
