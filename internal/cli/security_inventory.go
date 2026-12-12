package cli

import (
	"bufio"
	"io"
	"io/fs"
	"net/textproto"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

type inventoryItem struct {
	Package   string `json:"package"`
	Version   string `json:"version"`
	Ecosystem string `json:"ecosystem"`
	Source    string `json:"source"`
}

var (
	securityPin = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)(?:\[[^\]]+\])?\s*==\s*([A-Za-z0-9._+!-]+)\s*(?:;.*)?$`)
	securityNPX = regexp.MustCompile(`^(@[A-Za-z0-9._-]+/[A-Za-z0-9._-]+|[A-Za-z0-9._-]+)@([A-Za-z0-9._+-]+)$`)
	securityUVX = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)==([A-Za-z0-9._+!-]+)$`)
)

func securityInventory(c *Ctx) []inventoryItem {
	var items []inventoryItem
	if root, err := os.OpenRoot(home.Dir()); err == nil {
		defer root.Close()
		if !boolArg(c, "skip_venv") {
			items = append(items, securityVenv(root)...)
		}
		if !boolArg(c, "skip_plugins") {
			items = append(items, securityPlugins(root)...)
		}
	}
	if !boolArg(c, "skip_mcp") {
		items = append(items, securityMCP()...)
	}
	return items
}

// The Go binary has no Python import path. Read static descriptors within
// Hermes-managed environments without invoking an interpreter or importing a plugin.
func securityVenv(root *os.Root) []inventoryItem {
	var items []inventoryItem
	seen := map[[2]string]bool{}
	for _, dir := range []string{"hermes-agent/venv", "hermes-agent/.venv", "venv", ".venv"} {
		for _, pattern := range []string{"lib/python*/site-packages/*.dist-info/METADATA", "Lib/site-packages/*.dist-info/METADATA"} {
			entries, _ := fs.Glob(root.FS(), dir+"/"+pattern)
			for _, file := range entries {
				info, err := root.Lstat(file)
				if err != nil || !info.Mode().IsRegular() {
					continue
				}
				f, err := root.Open(file)
				if err != nil {
					continue
				}
				meta, err := textproto.NewReader(bufio.NewReader(io.LimitReader(f, 1<<20))).ReadMIMEHeader()
				f.Close()
				if err != nil && err != io.EOF {
					continue
				}
				name, v := strings.TrimSpace(meta.Get("Name")), strings.TrimSpace(meta.Get("Version"))
				if strings.EqualFold(strings.ReplaceAll(name, "_", "-"), "hermes-agent") && v == "0.0.0" {
					v = version.Version
				}
				if !securityUVX.MatchString(name + "==" + v) {
					continue
				}
				key := [2]string{strings.ToLower(name), v}
				if seen[key] {
					continue
				}
				seen[key] = true
				items = append(items, inventoryItem{name, v, "PyPI", "venv"})
			}
		}
	}
	return items
}

func securityProjectPins(text string) []string {
	var doc struct {
		Project struct {
			Dependencies []string            `toml:"dependencies"`
			Optional     map[string][]string `toml:"optional-dependencies"`
		} `toml:"project"`
	}
	if toml.Unmarshal([]byte(text), &doc) != nil {
		return nil
	}
	specs := doc.Project.Dependencies
	var keys []string
	for name := range doc.Project.Optional {
		keys = append(keys, name)
	}
	slices.Sort(keys)
	for _, name := range keys {
		specs = append(specs, doc.Project.Optional[name]...)
	}
	return specs
}

func securityPlugins(root *os.Root) []inventoryItem {
	dirs, _ := fs.ReadDir(root.FS(), "plugins")
	var items []inventoryItem
	for _, dir := range dirs {
		if !dir.IsDir() || strings.HasPrefix(dir.Name(), ".") {
			continue
		}
		for _, filename := range []string{"requirements.txt", "requirements-dev.txt", "pyproject.toml"} {
			file := path.Join("plugins", dir.Name(), filename)
			info, err := root.Lstat(file)
			if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
				continue
			}
			data, err := root.ReadFile(file)
			if err != nil {
				continue
			}
			text := strings.TrimPrefix(string(data), "\ufeff")
			specs := strings.Split(text, "\n")
			if filename == "pyproject.toml" {
				specs = securityProjectPins(text)
			}
			for _, spec := range specs {
				if m := securityPin.FindStringSubmatch(spec); m != nil {
					items = append(items, inventoryItem{m[1], m[2], "PyPI", "plugin:" + dir.Name()})
				}
			}
		}
	}
	return items
}

func securityMCP() []inventoryItem {
	_, servers, err := mcp.LoadMCPServersMap()
	if err != nil || servers == nil {
		return nil
	}
	var items []inventoryItem
	for _, name := range servers.Keys {
		server := subMap(servers, name)
		command := strings.ToLower(strings.TrimSpace(authString(server, "command")))
		var pattern *regexp.Regexp
		var ecosystem string
		switch {
		case strings.HasSuffix(command, "npx"):
			pattern, ecosystem = securityNPX, "npm"
		case strings.HasSuffix(command, "uvx"):
			pattern, ecosystem = securityUVX, "PyPI"
		default:
			continue
		}
		raw, _ := mget(server, "args")
		args, _ := raw.([]any)
		for _, arg := range args {
			token := pyval.Str(arg)
			if strings.HasPrefix(token, "-") {
				continue
			}
			if m := pattern.FindStringSubmatch(token); m != nil {
				items = append(items, inventoryItem{m[1], m[2], ecosystem, "mcp:" + name})
			}
			break
		}
	}
	return items
}
