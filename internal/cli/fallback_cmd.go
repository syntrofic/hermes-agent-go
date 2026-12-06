package cli

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/fallback_cmd.py + fallback_config.get_fallback_chain (v0.23.6).
// `fallback add` (model picker) and `fallback check` (runtime resolution) are not ported yet.
func init() {
	Register("fallback", cmdFallbackList)
	Register("fallback list", cmdFallbackList)
	Register("fallback remove", cmdFallbackRemove)
	Register("fallback clear", cmdFallbackClear)
}

const fallbackDocs = "https://hermes-agent.nousresearch.com/docs/user-guide/features/fallback-providers"

// pyTruthyStr is Python str(v or "").
func pyTruthyStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return ""
	case int64:
		if x == 0 {
			return ""
		}
		return strconv.FormatInt(x, 10)
	case float64:
		if x == 0 {
			return ""
		}
		return pyval.JSONDumps(x)
	case []any:
		if len(x) == 0 {
			return ""
		}
	case *pyval.Map:
		if len(x.Keys) == 0 {
			return ""
		}
	}
	return pyval.JSONDumps(v)
}

func normBaseURL(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(s), "/")
}

func iterFallbackEntries(raw any) []*pyval.Map {
	var cands []any
	switch x := raw.(type) {
	case *pyval.Map:
		cands = []any{x}
	case []any:
		cands = x
	}
	var out []*pyval.Map
	for _, c := range cands {
		e, ok := c.(*pyval.Map)
		if !ok {
			continue
		}
		prov := strings.TrimSpace(pyTruthyStr(e.M["provider"]))
		model := strings.TrimSpace(pyTruthyStr(e.M["model"]))
		if prov == "" || model == "" {
			continue
		}
		n := pyval.NewMap()
		for _, k := range e.Keys {
			n.Set(k, e.M[k])
		}
		n.Set("provider", prov)
		n.Set("model", model)
		if b := normBaseURL(e.M["base_url"]); b != "" {
			n.Set("base_url", b)
		}
		out = append(out, n)
	}
	return out
}

// FallbackChain is get_fallback_chain: fallback_providers then legacy fallback_model, deduplicated
// by (normalized provider, lowercased model, lowercased base_url).
func FallbackChain(cfg *pyval.Map) []*pyval.Map {
	if cfg == nil {
		return nil
	}
	seen := map[string]bool{}
	var chain []*pyval.Map
	for _, key := range []string{"fallback_providers", "fallback_model"} {
		for _, e := range iterFallbackEntries(cfg.M[key]) {
			id := provider.NormalizeProvider(strings.TrimSpace(pyTruthyStr(e.M["provider"]))) + "\x00" +
				strings.ToLower(strings.TrimSpace(pyTruthyStr(e.M["model"]))) + "\x00" + strings.ToLower(normBaseURL(e.M["base_url"]))
			if !seen[id] {
				seen[id] = true
				chain = append(chain, e)
			}
		}
	}
	return chain
}

func formatFallbackEntry(e *pyval.Map) string {
	get := func(k string) string {
		if v, ok := e.M[k]; ok {
			if s, ok := v.(string); ok {
				return s
			}
			return pyval.JSONDumps(v)
		}
		return "?"
	}
	s := fmt.Sprintf("%s  (via %s)", get("model"), get("provider"))
	if b := pyTruthyStr(e.M["base_url"]); b != "" {
		s += "  [" + b + "]"
	}
	return s
}

func pyEntries(n int) string {
	if n == 1 {
		return "1 entry"
	}
	return fmt.Sprintf("%d entries", n)
}

func printFallbackChain(w io.Writer, heading string, chain []*pyval.Map) {
	fmt.Fprintf(w, "  %s (%s):\n", heading, pyEntries(len(chain)))
	var b strings.Builder
	for i, e := range chain {
		fmt.Fprintf(&b, "    %d. %s\n", i+1, formatFallbackEntry(e))
	}
	fmt.Fprintln(w, b.String())
}

// loadFallbackConfig is load_config() for the keys fallback_cmd reads (user file over defaults).
func loadFallbackConfig() *pyval.Map {
	user, _ := config.LoadUser(home.ConfigPath())
	if user == nil {
		user = pyval.NewMap()
	}
	return user
}

func loadFallbackChain(c *Ctx, empty string) (*pyval.Map, []*pyval.Map) {
	cfg := loadFallbackConfig()
	chain := FallbackChain(cfg)
	if len(chain) == 0 {
		fmt.Fprintf(c.Stdout, "\n%s\n\n", empty)
	}
	return cfg, chain
}

func describePrimary(cfg *pyval.Map) string {
	switch m := cfg.M["model"].(type) {
	case *pyval.Map:
		prov := strings.TrimSpace(orQ(m.M["provider"]))
		if prov == "" {
			prov = "?"
		}
		model := pyTruthyStr(m.M["default"])
		if model == "" {
			model = pyTruthyStr(m.M["model"])
		}
		if model == "" {
			model = "?"
		}
		model = strings.TrimSpace(model)
		if model == "" {
			model = "?"
		}
		return model + "  (via " + prov + ")"
	case string:
		return strings.TrimSpace(m)
	}
	return ""
}

func orQ(v any) string {
	if s := pyTruthyStr(v); s != "" {
		return s
	}
	return "?"
}

func cmdFallbackList(c *Ctx) int {
	cfg, chain := loadFallbackChain(c, "  No fallback providers configured.")
	if len(chain) == 0 {
		fmt.Fprint(c.Stdout, "  Add one with:  hermes fallback add\n\n")
		return 0
	}
	fmt.Fprintln(c.Stdout)
	if p := describePrimary(cfg); p != "" {
		fmt.Fprintf(c.Stdout, "  Primary:   %s\n\n", p)
	}
	printFallbackChain(c.Stdout, "Fallback chain", chain)
	fmt.Fprintln(c.Stdout, "  Tried in order when the primary fails (rate-limit, 5xx, connection errors).")
	fmt.Fprintf(c.Stdout, "  Docs: %s\n\n", fallbackDocs)
	return 0
}

// writeFallbackChain is _write_chain + save_config.
func writeFallbackChain(chain []*pyval.Map) error {
	if err := home.EnsureSkeleton(); err != nil {
		return err
	}
	list := make([]any, len(chain))
	for i, e := range chain {
		list[i] = e
	}
	return config.UpdateUserConfig(home.ConfigPath(),
		config.KV{Key: "fallback_providers", Value: list},
		config.KV{Key: "fallback_model", Delete: true})
}

func cmdFallbackRemove(c *Ctx) int {
	_, chain := loadFallbackChain(c, "  No fallback providers configured — nothing to remove.")
	if len(chain) == 0 {
		return 0
	}
	// Official curses_radiolist returns the cancel value on non-TTY stdin. On a TTY Go uses the
	// official numbered fallback (the curses menu itself belongs to the TUI group).
	idx := -1
	if stdinIsTTY(c.Stdin) {
		items := []string{}
		for _, e := range chain {
			items = append(items, formatFallbackEntry(e))
		}
		items = append(items, "Cancel")
		fmt.Fprint(c.Stdout, "\n  Select a fallback to remove:\n  Select by number, Enter to confirm.\n\n")
		for i, l := range items {
			mark := "(○)"
			if i == 0 {
				mark = "(●)"
			}
			fmt.Fprintf(c.Stdout, "  %s %2d. %s\n", mark, i+1, l)
		}
		fmt.Fprint(c.Stdout, "\n  Choice [default 1]: ")
		line, err := bufio.NewReader(c.Stdin).ReadString('\n')
		switch v := strings.TrimSpace(line); {
		case err != nil && line == "":
		case v == "":
			idx = 0
		default:
			if n, e := strconv.Atoi(v); e == nil {
				idx = n - 1
				if idx < 0 || idx >= len(items) {
					idx = 0
				}
			}
		}
	}
	if idx < 0 || idx >= len(chain) {
		fmt.Fprint(c.Stdout, "\n  Cancelled — no change.\n")
		return 0
	}
	removed := chain[idx]
	chain = append(chain[:idx:idx], chain[idx+1:]...)
	if err := writeFallbackChain(chain); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "\n  Removed fallback: %s\n", formatFallbackEntry(removed))
	if len(chain) > 0 {
		fmt.Fprintf(c.Stdout, "  Chain is now %s long.\n\n", pyEntries(len(chain)))
	} else {
		fmt.Fprint(c.Stdout, "  Fallback chain is now empty.\n\n")
	}
	return 0
}

func cmdFallbackClear(c *Ctx) int {
	_, chain := loadFallbackChain(c, "  No fallback providers configured — nothing to clear.")
	if len(chain) == 0 {
		return 0
	}
	fmt.Fprintln(c.Stdout)
	printFallbackChain(c.Stdout, "Current fallback chain", chain)
	fmt.Fprint(c.Stdout, "  Clear all entries? [y/N]: ")
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprint(c.Stdout, "\n  Cancelled.\n")
		return 0
	}
	if r := strings.ToLower(strings.TrimSpace(line)); r != "y" && r != "yes" {
		fmt.Fprint(c.Stdout, "  Cancelled — no change.\n")
		return 0
	}
	if err := writeFallbackChain(nil); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, "\n  Fallback chain cleared.\n\n")
	return 0
}
