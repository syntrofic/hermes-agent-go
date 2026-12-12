package tuigateway

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
)

//go:embed contracts/commands.json
var commandMetadata []byte

type completionItem struct {
	Text         string `json:"text"`
	Display      string `json:"display"`
	Meta         string `json:"meta"`
	Kind         string `json:"kind,omitempty"`
	score, usage int
	origin       string
}

type commandData struct {
	Catalog     map[string]any
	Completions []completionItem
	Browse      []completionItem
}

func init() {
	Register("commands.catalog", func(c Conn, id any, p map[string]any) any {
		data, err := commandDiscovery(p)
		if err != nil {
			return Err(id, 4064, err.Error())
		}
		return OK(id, data.Catalog)
	})
	Register("command.resolve", func(c Conn, id any, p map[string]any) any {
		name := strOrEmpty(p["name"])
		if cmd := slash.Resolve(name); cmd != nil {
			return OK(id, map[string]any{"canonical": cmd.Name, "description": cmd.Description, "category": cmd.Category})
		}
		if p["name"] == nil {
			name = "None"
		}
		return Err(id, 4011, "unknown command: "+name)
	})
}

func commandDiscovery(p map[string]any) (commandData, error) {
	sid := strOrEmpty(p["session_id"])
	dir, platform := gatewayAppSession(sid)
	var data commandData
	if profile := strings.TrimSpace(strOrEmpty(p["profile"])); profile != "" && findLive(sid) == nil {
		var ok bool
		dir, ok = projectHome(profile)
		if !ok {
			return data, fmt.Errorf("Profile '%s' does not exist.", profile)
		}
	}
	if err := json.Unmarshal(commandMetadata, &data); err != nil {
		return data, err
	}
	if strOrEmpty(p["text"]) == "/" {
		data.Completions = data.Browse
	}
	cat := data.Catalog
	canon := cat["canon"].(map[string]any)
	pairs := cat["pairs"].([]any)
	if cfg, e := config.LoadUser(filepath.Join(dir, "config.yaml")); e == nil && cfg != nil {
		if quick, ok := cfg.M["quick_commands"].(*pyval.Map); ok && len(quick.M) > 0 {
			group := []any{}
			for _, name := range slices.Sorted(maps.Keys(quick.M)) {
				entry, ok := quick.M[name].(*pyval.Map)
				if !ok {
					continue
				}
				desc := strOrEmpty(entry.M["description"])
				if desc == "" {
					switch k := strOrEmpty(entry.M["type"]); k {
					case "exec":
						desc = "exec: " + strOrEmpty(entry.M["command"])
					case "alias":
						desc = "alias → " + strOrEmpty(entry.M["target"])
					case "":
						desc = "quick command"
					default:
						desc = k
					}
				}
				key := "/" + name
				row := []string{key, desc}
				group = append(group, row)
				pairs = append(pairs, row)
				canon[strings.ToLower(key)] = key
			}
			cat["categories"] = append(cat["categories"].([]any), map[string]any{"name": "User commands", "pairs": group})
		}
	}
	opts := skills.DefaultScanOpts()
	opts.HermesHome = dir
	opts.Cwd = completionCWD(p)
	opts.SessionPlatform = platform
	publishSkillScope(opts)
	entries := map[string]skills.ListEntry{}
	for _, entry := range skills.ListEntries(opts) {
		slug := skillCommandSlug(entry.Name)
		if slug == "" || slash.Resolve(slug) != nil {
			continue
		}
		if _, ok := entries[slug]; !ok {
			entries[slug] = entry
		}
	}
	skillData := cat["skills"].(map[string]any)
	usage := map[string]map[string]int{}
	readJSON := func(rel string, out any) {
		if b, e := os.ReadFile(filepath.Join(dir, "skills", rel)); e == nil {
			_ = json.Unmarshal(b, out)
		}
	}
	readJSON(".usage.json", &usage)
	var hub struct{ Skills map[string]json.RawMessage }
	readJSON(".hub/lock.json", &hub)
	bundled := map[string]bool{}
	if b, e := os.ReadFile(filepath.Join(dir, "skills", ".bundled_manifest")); e == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if fields := strings.Fields(line); len(fields) > 0 {
				bundled[filepath.Base(fields[0])] = true
			}
		}
	}
	for _, slug := range slices.Sorted(maps.Keys(entries)) {
		entry := entries[slug]
		row := usage[entry.Name]
		count := row["use_count"] + row["view_count"] + row["patch_count"]
		origin := "local"
		if hub.Skills[entry.Name] != nil {
			origin = "hub"
		} else if bundled[entry.Name] {
			origin = "bundled"
		}
		skillData["/"+slug] = map[string]any{"usage": count, "origin": origin}
		pairs = append(pairs, []string{"/" + slug, entry.Description})
		data.Completions = append(data.Completions, completionItem{Text: slug, Display: "/" + slug, Meta: "⚡ " + entry.Description, Kind: "skill", usage: count, origin: origin})
	}
	cat["pairs"], cat["skill_count"] = pairs, len(skillData)
	return data, nil
}

var completionTokens = regexp.MustCompile("[^a-z0-9]+")

func completionScore(value, query string) int {
	v := strings.ToLower(value)
	best := 10
	for _, field := range append(completionTokens.Split(v, -1), v) {
		switch {
		case field == query:
			return 0
		case strings.HasPrefix(field, query):
			best = min(best, 1)
		case strings.Contains(field, query):
			best = min(best, 2)
		}
	}
	return best
}

func completeSlash(c Conn, id any, p map[string]any) any {
	text := strOrEmpty(p["text"])
	if !strings.HasPrefix(text, "/") {
		return OK(id, map[string]any{"items": []any{}})
	}
	data, err := commandDiscovery(p)
	if err != nil {
		return Err(id, 4064, err.Error())
	}
	prefix := strings.ToLower(text)
	head, partial, args := strings.Cut(prefix, " ")
	replace := 1
	var commands, extra, sk []completionItem
	if args {
		replace = utf8.RuneCountInString(text[:strings.LastIndex(text, " ")+1])
		subs, _ := data.Catalog["sub"].(map[string]any)[head].([]any)
		for _, row := range subs {
			k := strOrEmpty(row)
			if strings.HasPrefix(k, partial) && k != partial {
				commands = append(commands, completionItem{Text: k, Display: k, Kind: "command"})
			}
		}
		if head == "/verbose" {
			for _, row := range [][2]string{{"details", "Control agent detail visibility"}, {"density", "Toggle compact display mode"}} {
				if strings.HasPrefix(row[0], partial) && row[0] != partial {
					commands = append(commands, completionItem{Text: row[0], Display: row[0], Meta: row[1], Kind: "command"})
				}
			}
		}
		if prefix == "/verbose details" || strings.HasPrefix(prefix, "/verbose details ") {
			commands, replace = detailsCompletions(prefix, replace)
		}
	} else {
		word := strings.TrimLeft(prefix, "/")
		for _, item := range data.Completions {
			if strings.HasPrefix(item.Text, "/") {
				if strings.HasPrefix(item.Text, prefix) {
					extra = append(extra, item)
				}
				continue
			}
			if word != "" {
				item.score = min(completionScore(item.Text, word), 3+completionScore(item.Meta, word))
				if item.score > 5 {
					continue
				}
				if item.Text == word && word != "model" && word != "skin" && word != "personality" {
					item.Text += " "
				}
			}
			if item.Kind == "skill" {
				if word == "" && item.usage == 0 && item.origin == "bundled" {
					continue
				}
				sk = append(sk, item)
			} else {
				commands = append(commands, item)
			}
		}
		sort.SliceStable(commands, func(i, j int) bool { return commands[i].score < commands[j].score })
		sort.SliceStable(sk, func(i, j int) bool {
			if sk[i].score != sk[j].score {
				return sk[i].score < sk[j].score
			}
			if sk[i].usage != sk[j].usage {
				return sk[i].usage > sk[j].usage
			}
			return sk[i].Text < sk[j].Text
		})
	}
	if prefix != "/" && len(commands) > 30 {
		commands = commands[:30]
	}
	items := append([]completionItem{}, commands...)
	items = append(items, sk[:min(30, len(sk))]...)
	items = append(items, extra...)
	return OK(id, map[string]any{"items": items, "replace_from": replace})
}

func detailsCompletions(text string, pos int) ([]completionItem, int) {
	rest := strings.TrimPrefix(text, "/verbose details")
	lead := ""
	if rest == "" {
		pos = utf8.RuneCountInString(text)
		lead = " "
	}
	section, word, hasSection := strings.Cut(strings.TrimPrefix(rest, " "), " ")
	modes := []string{"hidden", "collapsed", "expanded"}
	sections := []string{"thinking", "tools", "subagents", "activity"}
	list := append(append(modes, "cycle"), sections...)
	if hasSection {
		if !slices.Contains(sections, section) {
			return nil, pos
		}
		list = append(modes, "reset")
	} else {
		word = section
	}
	var items []completionItem
	for _, v := range list {
		if v == word || !strings.HasPrefix(v, word) {
			continue
		}
		label := "global mode"
		switch {
		case v == "cycle":
			label = "cycle global mode"
		case v == "reset":
			label = "clear " + section + " override"
		case hasSection:
			label = "set " + section
		case slices.Contains(sections, v):
			label = "section override"
		}
		items = append(items, completionItem{Text: lead + v, Display: lead + v, Meta: label})
	}
	return items, pos
}
