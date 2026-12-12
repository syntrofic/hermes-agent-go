package cli

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	for _, path := range []string{"peer", "peer add", "peer remove", "peer list", "peer dm", "peer run", "peer status", "peer stop"} {
		Register(path, cmdPeer)
	}
}

var peerName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,63}$")

func peerKeyEnv(name string) string {
	return "HERMES_PEER_" + strings.ReplaceAll(strings.ToUpper(name), "-", "_") + "_KEY"
}

func peerSecret(name string) string {
	key, _ := config.GetEnvValuePreferDotenv(peerKeyEnv(name))
	return strings.TrimSpace(key)
}

func peerDisplay(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
}

func peerURLValid(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" &&
		u.User == nil && u.Fragment == "" && u.RawQuery == "" && !u.ForceQuery
}

func cmdPeer(c *Ctx) int {
	action := strArg(c, "peer_action")
	name := strings.ToLower(strings.TrimSpace(strArg(c, "name")))
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		fmt.Fprintln(c.Stderr, "Could not read peer configuration.")
		return 1
	}
	peers, _ := cfg.M["bot_peers"].(*pyval.Map)
	if peers == nil {
		peers = pyval.NewMap()
		cfg.Set("bot_peers", peers)
	}
	switch action {
	case "", "list", "ls":
		if len(peers.Keys) == 0 {
			fmt.Fprintln(c.Stdout, "No peers registered. Add one: hermes peer add <name> --url http://host:port --key <API_SERVER_KEY>")
		}
		names := slices.Clone(peers.Keys)
		slices.Sort(names)
		for _, n := range names {
			entry, _ := peers.M[n].(*pyval.Map)
			target := authString(entry, "url")
			if !peerURLValid(target) {
				target = "?"
			}
			note := strings.TrimSpace(authString(entry, "note"))
			if note != "" {
				note = " — " + note
			}
			key := peerSecret(n)
			summary := "key set"
			if key == "" {
				summary = "NO KEY (" + peerKeyEnv(n) + " unset)"
			} else {
				note = strings.ReplaceAll(note, key, "<redacted>")
				target = strings.ReplaceAll(target, key, "<redacted>")
			}
			fmt.Fprintf(c.Stdout, "%s\t%s\t[%s]%s\n", peerDisplay(n), peerDisplay(target), summary, peerDisplay(note))
		}
		return 0
	case "add", "set":
		if !peerName.MatchString(name) {
			fmt.Fprintf(c.Stderr, "Invalid peer name: %s (lowercase, digits, -, _; max 64)\n", pyval.Repr(name))
			return 2
		}
		raw := strings.TrimSpace(strArg(c, "url"))
		if !peerURLValid(raw) {
			fmt.Fprintln(c.Stderr, "Peer --url must be an http(s) gateway base URL, e.g. http://spark.lan:8377")
			return 2
		}
		key := strings.TrimSpace(strArg(c, "key"))
		if strings.ContainsAny(key, "\r\n\x00") {
			fmt.Fprintln(c.Stderr, "Invalid peer API key.")
			return 2
		}
		entry := pyval.NewMap()
		entry.Set("url", strings.TrimRight(raw, "/"))
		if note := strArg(c, "note"); note != "" {
			entry.Set("note", strings.TrimSpace(note))
		}
		peers.Set(name, entry)
		if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
			fmt.Fprintln(c.Stderr, "Could not save peer configuration.")
			return 1
		}
		if key != "" {
			if err := config.SaveEnvValue(peerKeyEnv(name), key); err != nil {
				fmt.Fprintln(c.Stderr, "Could not save peer API key.")
				return 1
			}
			fmt.Fprintf(c.Stdout, "Peer '%s' saved (%s) — key stored as %s in ~/.hermes/.env\n", name, strings.ReplaceAll(raw, key, "<redacted>"), peerKeyEnv(name))
		} else {
			fmt.Fprintf(c.Stdout, "Peer '%s' saved (%s). No key given — set the peer's API_SERVER_KEY with:\n  hermes peer add %s --url %s --key <key>\n  (or add %s=<key> to ~/.hermes/.env)\n", name, raw, name, raw, peerKeyEnv(name))
		}
		return 0
	case "remove", "rm":
		if _, ok := peers.M[name]; !ok {
			fmt.Fprintf(c.Stderr, "No peer named '%s'.\n", peerDisplay(name))
			return 1
		}
		peers.Delete(name)
		if err := config.SaveConfig(home.ConfigPath(), cfg); err != nil {
			fmt.Fprintln(c.Stderr, "Could not save peer configuration.")
			return 1
		}
		fmt.Fprintf(c.Stdout, "Peer '%s' removed (its %s entry in .env is kept; delete it manually if unused).\n", peerDisplay(name), peerDisplay(peerKeyEnv(name)))
		return 0
	}
	name, profile, _ := strings.Cut(strings.TrimSpace(strArg(c, "target")), "/")
	name, profile = strings.TrimSpace(name), strings.TrimSpace(profile)
	if name == "" {
		fmt.Fprintln(c.Stderr, "Peer name required (hermes peer dm <peer>[/<agent>] ...)")
		return 2
	}
	if profile != "" && !peerName.MatchString(strings.ToLower(profile)) {
		fmt.Fprintf(c.Stderr, "Invalid agent/profile name: %s\n", pyval.Repr(profile))
		return 2
	}
	entry, _ := peers.M[name].(*pyval.Map)
	if !peerName.MatchString(name) || !peerURLValid(authString(entry, "url")) {
		fmt.Fprintf(c.Stderr, "No peer named '%s'. Run: hermes peer list\n", peerDisplay(name))
		return 1
	}
	p := peerClient{name: name, profile: strings.ToLower(profile), key: peerSecret(name), base: strings.TrimRight(authString(entry, "url"), "/")}
	if p.key == "" {
		fmt.Fprintf(c.Stderr, "No API key for peer '%s'. Set it: hermes peer add %s --url <url> --key <key> (or add %s=<key> to ~/.hermes/.env)\n", name, name, peerKeyEnv(name))
		return 1
	}
	if p.profile != "" {
		p.base += "/p/" + p.profile
	}
	if p.profile == "hermes" && p.unknownProfile() {
		fmt.Fprintf(c.Stderr, "Peer '%s' answered that it serves no 'hermes' profile. That answer is ambiguous: an up-to-date gateway gives it when it does not serve its default profile, and an older one also when it has a 'hermes' profile it does not serve. If the peer serves its default profile, address that bot as %s/default.\n", name, name)
		return 1
	}
	if action == "status" || action == "stop" {
		return p.control(c, action)
	}
	message := strings.TrimSpace(strArg(c, "message"))
	if message == "" && !interactive(c) {
		raw, _ := io.ReadAll(c.Stdin)
		message = strings.TrimSpace(string(raw))
	}
	if message == "" {
		fmt.Fprintln(c.Stderr, "Message required (argument or stdin).")
		return 2
	}
	return p.turn(c, action, message)
}
