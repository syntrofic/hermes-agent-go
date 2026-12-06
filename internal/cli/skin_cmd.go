package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skins"
)

// Official hermes_cli/skin_cmd.py (v0.23.6).
func init() {
	Register("skin", cmdSkinList)
	Register("skin list", cmdSkinList)
	Register("skin use", cmdSkinUse)
	Register("skin set", cmdSkinSet)
}

var skinHexRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func activeSkin() string {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return "default"
	}
	d, _ := cfg.M["display"].(*pyval.Map)
	if d == nil {
		return "default"
	}
	if s := pyTruthyStr(d.M["skin"]); s != "" {
		if str, ok := d.M["skin"].(string); ok {
			return str
		}
		return pyval.Str(d.M["skin"])
	}
	return "default"
}

func cmdSkinList(c *Ctx) int {
	active := activeSkin()
	for _, s := range skins.List() {
		mark := " "
		if s.Name == active {
			mark = "*"
		}
		fmt.Fprintf(c.Stdout, "%s %s %s %s\n", mark, pyLJust(s.Name, 16), pyLJust(s.Source, 8), s.Description)
	}
	return 0
}

// skinUse is _use: `config set display.skin <name>` with force.
func skinUse(c *Ctx, name string) int {
	res, err := config.Set("display.skin", name, true)
	if err != nil {
		return writeCLIError(c, err)
	}
	fmt.Fprint(c.Stdout, res.Stdout)
	return 0
}

func cmdSkinUse(c *Ctx) int {
	name := strArg(c, "name")
	if code := skinUse(c, name); code != 0 {
		return code
	}
	fmt.Fprintf(c.Stdout, "✓ active skin → %s (live within ~1s)\n", name)
	return 0
}

func cmdSkinSet(c *Ctx) int {
	key, value := strArg(c, "key"), strArg(c, "value")
	if !skinHexRE.MatchString(value) {
		fmt.Fprintf(c.Stderr, "✗ %s is not a #rrggbb hex color\n", pyval.Repr(value))
		return 1
	}
	name := strArg(c, "skin")
	if name == "" {
		name = activeSkin()
	}
	path := filepath.Join(skins.Dir(), name+".yaml")
	var data *pyval.Map
	target := name
	if _, err := os.Stat(path); err == nil {
		b, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
			b = b[3:]
		}
		v, err := pyval.FromYAML(b)
		if err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		data, _ = v.(*pyval.Map)
		if data == nil {
			data = pyval.NewMap()
		}
	} else {
		r := skins.LoadBuiltinOrDefault(name)
		if !r.Found {
			fmt.Fprintf(c.Stderr, "Skin '%s' not found, using default\n", name)
		}
		target = name + "-custom"
		path = filepath.Join(skins.Dir(), target+".yaml")
		data = pyval.NewMap()
		data.Set("name", target)
		data.Set("description", fmt.Sprintf("%s + custom %s", name, key))
		data.Set("colors", copyMap(r.Colors))
		data.Set("branding", copyMap(r.Branding))
		data.Set("tool_prefix", r.ToolPrefix)
	}
	colors, ok := data.M["colors"].(*pyval.Map)
	if !ok {
		colors = pyval.NewMap()
		data.Set("colors", colors)
	}
	colors.Set(key, value)
	if _, has := data.M["name"]; !has {
		data.Set("name", target)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if err := atomicWriteFile(path, []byte(pyval.YAMLDump(data)+"\n")); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if target != name {
		var discard Ctx = *c
		if code := skinUse(&discard, target); code != 0 {
			return code
		}
	}
	fmt.Fprintf(c.Stdout, "✓ %s = %s in %s/skins/%s.yaml (live within ~1s)\n", key, value, home.Display(), target)
	return 0
}

func copyMap(m *pyval.Map) *pyval.Map {
	out := pyval.NewMap()
	if m != nil {
		for _, k := range m.Keys {
			out.Set(k, m.M[k])
		}
	}
	return out
}

// atomicWriteFile is utils.atomic_*_write: temp file in the same directory, fsync, rename.
func atomicWriteFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	os.Chmod(tmp, mode)
	return os.Rename(tmp, path)
}
