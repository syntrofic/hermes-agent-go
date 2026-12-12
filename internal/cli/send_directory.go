package cli

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Aliases overlay the cached directory on every read. A new alias can be used
// before the destination first sends an inbound message to the gateway.
func sendDirectory() *pyval.Map {
	platforms := pyval.NewMap()
	if data, ok := readJSONFile(filepath.Join(home.Dir(), "channel_directory.json")).(*pyval.Map); ok {
		if cached, ok := data.M["platforms"].(*pyval.Map); ok {
			platforms = cached
		}
	}
	if aliases, ok := readJSONFile(filepath.Join(home.Dir(), "channel_aliases.json")).(*pyval.Map); ok {
		for _, platform := range aliases.Keys {
			names, ok := aliases.M[platform].(*pyval.Map)
			if !ok {
				continue
			}
			rows, _ := platforms.M[platform].([]any)
			for _, id := range names.Keys {
				label, _ := names.M[id].(string)
				label = strings.TrimSpace(label)
				if label == "" {
					continue
				}
				found := false
				for _, raw := range rows {
					if ch, ok := raw.(*pyval.Map); ok && ch.M["id"] == id {
						ch.Set("name", label)
						found = true
					}
				}
				if !found {
					kind := "dm"
					if strings.HasSuffix(id, "@g.us") {
						kind = "group"
					}
					rows = append(rows, peerObject("id", id, "name", label, "thread_id", nil, "type", kind))
				}
			}
			platforms.Set(platform, rows)
		}
	}
	for _, p := range gateway.ConfiguredPlatforms() {
		if _, ok := platforms.Get(p.Name); !ok && p.Configured {
			platforms.Set(p.Name, []any{})
		}
	}
	return platforms
}

func sendChannels(platforms *pyval.Map, name string) []*pyval.Map {
	raw, _ := platforms.M[name].([]any)
	var rows []*pyval.Map
	for _, item := range raw {
		if row, ok := item.(*pyval.Map); ok {
			rows = append(rows, row)
		}
	}
	return rows
}

func channelLabel(platform string, ch *pyval.Map) string {
	label := authString(ch, "name")
	if platform == "discord" {
		if authString(ch, "guild") != "" {
			label = "#" + label
		}
	} else if kind := authString(ch, "type"); kind != "" {
		label += " (" + kind + ")"
	}
	return label
}

func resolveSendChannel(plat, ref string) string {
	channels := sendChannels(sendDirectory(), plat)
	for _, ch := range channels {
		if ch.M["id"] == ref {
			return ref
		}
	}
	normalize := func(s string) string { return strings.TrimSpace(strings.TrimLeft(strings.ToLower(s), "#")) }
	query := normalize(ref)
	var partial []string
	for _, ch := range channels {
		name, id := normalize(authString(ch, "name")), authString(ch, "id")
		if query == name || query == normalize(channelLabel(plat, ch)) {
			return id
		}
		if guild, entry, ok := strings.Cut(query, "/"); ok && guild == normalize(authString(ch, "guild")) && normalize(entry) == name {
			return id
		}
		if strings.HasPrefix(name, query) {
			partial = append(partial, id)
		}
	}
	if len(partial) == 1 {
		return partial[0]
	}
	return ""
}

func listSendTargets(c *Ctx) int {
	filter := strArg(c, "message")
	platforms := sendDirectory()
	names := slices.Clone(platforms.Keys)
	slices.Sort(names)
	if filter != "" {
		filtered := pyval.NewMap()
		for _, name := range names {
			if strings.EqualFold(name, strings.TrimSpace(filter)) {
				filtered.Set(name, platforms.M[name])
			}
		}
		if len(filtered.Keys) == 0 {
			configured := strings.Join(names, ", ")
			if configured == "" {
				configured = "(none)"
			}
			fmt.Fprintf(c.Stderr, "hermes send: no targets found for platform '%s'. Configured: %s\n", peerDisplay(filter), peerDisplay(configured))
			return 1
		}
		platforms, names = filtered, filtered.Keys
	}
	if boolArg(c, "json") {
		fmt.Fprintln(c.Stdout, pyJSONIndent2(peerObject("platforms", platforms)))
		return 0
	}
	if len(names) == 0 {
		fmt.Fprintln(c.Stdout, "No messaging platforms configured or no channels discovered yet.")
		fmt.Fprintln(c.Stdout, "Set one up with `hermes gateway setup`, or run the gateway once so")
		fmt.Fprintf(c.Stdout, "channel discovery can populate %s.\n", filepath.Join(home.Dir(), "channel_directory.json"))
		if root := home.DefaultRoot(); root != home.Dir() {
			if _, err := os.Stat(filepath.Join(root, "channel_directory.json")); err == nil {
				fmt.Fprintf(c.Stdout, "A gateway running from %s already has %s; this shell is scoped to profile home %s, which has none.\n", root, filepath.Join(root, "channel_directory.json"), home.Dir())
			}
		}
		return 0
	}
	if filter == "" {
		fmt.Fprint(c.Stdout, "Available messaging targets:\n\n")
	}
	for _, name := range names {
		rows := sendChannels(platforms, name)
		if filter != "" {
			fmt.Fprintf(c.Stdout, "%s:\n", peerDisplay(name))
			if len(rows) == 0 {
				fmt.Fprintln(c.Stdout, "  (no channels discovered yet)")
				continue
			}
			for _, ch := range rows {
				label, id := authString(ch, "name"), authString(ch, "id")
				if label == "" {
					label = "?"
				}
				if id == "" {
					id = authString(ch, "chat_id")
				}
				if id != "" && id != label {
					label += "  [" + id + "]"
				}
				fmt.Fprintf(c.Stdout, "  %s:%s\n", peerDisplay(name), peerDisplay(label))
			}
		} else if name == "discord" && len(rows) > 0 {
			groups := map[string][]*pyval.Map{}
			var guilds []string
			for _, ch := range rows {
				g := authString(ch, "guild")
				if groups[g] == nil && g != "" {
					guilds = append(guilds, g)
				}
				groups[g] = append(groups[g], ch)
			}
			slices.Sort(guilds)
			if groups[""] != nil {
				guilds = append(guilds, "")
			}
			for _, g := range guilds {
				group, title := groups[g], g
				if g == "" {
					title = "DMs"
				} else {
					slices.SortStableFunc(group, func(a, b *pyval.Map) int { return cmp.Compare(authString(a, "name"), authString(b, "name")) })
				}
				fmt.Fprintf(c.Stdout, "Discord (%s):\n", peerDisplay(title))
				for _, ch := range group {
					fmt.Fprintf(c.Stdout, "  discord:%s\n", peerDisplay(channelLabel(name, ch)))
				}
			}
		} else {
			label := peerDisplay(strings.ReplaceAll(strings.Title(strings.ReplaceAll(name, "_", " ")), " ", "_"))
			fmt.Fprintf(c.Stdout, "%s:\n", label)
			if len(rows) == 0 {
				fmt.Fprintf(c.Stdout, "  (no channels discovered yet — send directly with %s:<chat_id>, or bare '%s' for the home channel)\n", peerDisplay(name), peerDisplay(name))
			}
			for _, ch := range rows {
				fmt.Fprintf(c.Stdout, "  %s:%s\n", peerDisplay(name), peerDisplay(channelLabel(name, ch)))
			}
		}
		fmt.Fprintln(c.Stdout)
	}
	if filter == "" {
		fmt.Fprintln(c.Stdout, "Use these as the \"target\" parameter when sending.")
		fmt.Fprintln(c.Stdout, "Bare platform name (e.g. \"telegram\") sends to home channel.")
	}
	return 0
}
