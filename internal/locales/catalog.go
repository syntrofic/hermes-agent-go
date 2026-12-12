// Package locales provides profile-scoped catalogs for the Go runtime and
// clients. The bundled core messages are rendered in-process. Clients already
// have core strings, so their core catalog carries only overrides.
package locales

import (
	"embed"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"gopkg.in/yaml.v3"
)

//go:embed data/*.yaml data/_keys.*.json metadata.json
var files embed.FS

type Option struct {
	ID       string   `json:"id"`
	Endonym  string   `json:"endonym"`
	RTL      bool     `json:"rtl"`
	Source   string   `json:"source"`
	Surfaces []string `json:"surfaces"`
}
type key struct{ lang, surface string }
type messages = map[string]string
type Catalog struct {
	options   map[string]Option
	overrides map[key]messages
	customDir string
}

var surfaces = []string{"core", "tui", "desktop"}
var localeName = regexp.MustCompile(`^([a-z]{2,3}(?:-[a-z0-9]{2,8})*)(?:\.(core|desktop|tui))?\.ya?ml$`)
var metadata struct {
	Options []Option
	Aliases map[string]string
}
var cached sync.Map

func init() {
	raw, err := files.ReadFile("metadata.json")
	if err != nil {
		panic(err)
	}
	if err = json.Unmarshal(raw, &metadata); err != nil {
		panic(err)
	}
}
func flatten(raw []byte) messages {
	out := messages{}
	var root yaml.Node
	if yaml.Unmarshal(raw, &root) != nil || len(root.Content) == 0 {
		return out
	}
	var visit func(*yaml.Node, string, int)
	visit = func(n *yaml.Node, prefix string, depth int) {
		if depth > 100 {
			return
		}
		switch n.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := n.Content[i].Value
				if prefix != "" {
					k = prefix + "." + k
				}
				visit(n.Content[i+1], k, depth+1)
			}
		case yaml.ScalarNode:
			if n.ShortTag() == "!!str" {
				if n.Style == 0 {
					switch strings.ToLower(n.Value) {
					case "yes", "no", "on", "off":
						return
					}
				}
				out[prefix] = n.Value
			}
		}
	}
	visit(root.Content[0], "", 0)
	return out
}
func filename(k key) string {
	if k.surface == "core" {
		return k.lang + ".yaml"
	}
	return k.lang + "." + k.surface + ".yaml"
}
func readLocal(dir, name string) messages {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 8<<20 {
		return nil
	}
	f, err := root.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	if opened, e := f.Stat(); e != nil || !os.SameFile(st, opened) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, 8<<20))
	if err != nil {
		return nil
	}
	return flatten(data)
}
func (c *Catalog) bundled(k key) messages {
	if c.customDir != "" {
		return readLocal(c.customDir, filename(k))
	}
	if data, ok := cached.Load(k); ok {
		return data.(messages)
	}
	raw, e := files.ReadFile("data/" + filename(k))
	if e != nil {
		return nil
	}
	m := flatten(raw)
	cached.Store(k, m)
	return m
}
func New(home string) *Catalog {
	c := &Catalog{options: map[string]Option{}, overrides: map[key]messages{}, customDir: strings.TrimSpace(os.Getenv("HERMES_BUNDLED_LOCALES"))}
	for _, opt := range metadata.Options {
		opt.Surfaces = slices.Clone(opt.Surfaces)
		if c.customDir != "" {
			opt.Surfaces = []string{}
		}
		c.options[opt.ID] = opt
	}
	if c.customDir != "" {
		c.scan(c.customDir, nil, true)
	}
	c.scan(filepath.Join(home, "locales"), nil, false)
	for _, pack := range plugins.LocalePacks(home) {
		c.scan(pack.Dir, &pack, false)
	}
	return c
}
func (c *Catalog) scan(dir string, pack *plugins.LocalePack, bundled bool) {
	if st, e := os.Lstat(dir); e != nil || !st.IsDir() {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		m := localeName.FindStringSubmatch(entry.Name())
		if m == nil {
			continue
		}
		k := key{m[1], m[2]}
		if k.surface == "" {
			k.surface = "core"
		}
		opt, known := c.options[k.lang]
		if !known {
			if bundled {
				continue
			}
			opt = Option{ID: k.lang, Endonym: k.lang, Source: "overlay", Surfaces: []string{}}
		}
		populated := bundled
		if !bundled {
			name := filename(k)
			if pack != nil {
				name = entry.Name()
			}
			values := readLocal(dir, name)
			if len(values) > 0 {
				if c.overrides[k] == nil {
					c.overrides[k] = messages{}
				}
				maps.Copy(c.overrides[k], values)
				populated = true
			}
		}
		if pack != nil {
			if !populated {
				continue
			}
			if !slices.ContainsFunc(metadata.Options, func(o Option) bool { return o.ID == k.lang }) {
				if name := pack.Names[k.lang]; name != "" {
					opt.Endonym = name
				}
				opt.RTL = pack.RTL[k.lang]
			}
			opt.Source = "plugin:" + pack.Name
		}
		if populated && !slices.Contains(opt.Surfaces, k.surface) {
			opt.Surfaces = append(opt.Surfaces, k.surface)
			slices.SortFunc(opt.Surfaces, func(a, b string) int { return slices.Index(surfaces, a) - slices.Index(surfaces, b) })
		}
		c.options[k.lang] = opt
	}
}
func (c *Catalog) Resolve(value string) string {
	raw := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(value)), "_", "-")
	base, _, _ := strings.Cut(raw, "-")
	for _, id := range []string{raw, metadata.Aliases[raw], base} {
		if _, ok := c.options[id]; ok {
			return id
		}
	}
	return "en"
}
func (c *Catalog) Languages() []Option {
	out := []Option{c.options["en"]}
	for _, id := range slices.Sorted(maps.Keys(c.options)) {
		if id != "en" {
			out = append(out, c.options[id])
		}
	}
	return out
}
func ValidSurface(s string) bool { return slices.Contains(surfaces, s) }
func (c *Catalog) Messages(language, surface string) messages {
	k := key{c.Resolve(language), surface}
	out := messages{}
	if !ValidSurface(surface) {
		return out
	}
	if surface != "core" {
		maps.Copy(out, c.bundled(k))
	}
	maps.Copy(out, c.overrides[k])
	return out
}
func (c *Catalog) Text(language, name string) string {
	for _, id := range []string{c.Resolve(language), "en"} {
		k := key{id, "core"}
		if value, ok := c.overrides[k][name]; ok {
			return value
		}
		if value, ok := c.bundled(k)[name]; ok {
			return value
		}
	}
	return name
}
