package plugins

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/rich"
)

// WritePackReview is official render_pack_review via rich.Table + markup lines.
func WritePackReview(w io.Writer, pack *PluginPack, resolved []ResolvedPackPlugin) {
	if pack == nil {
		return
	}
	header := "[bold]" + pack.Name + "[/bold]"
	if pack.Version != "" {
		header += " v" + pack.Version
	}
	if pack.Author != "" {
		header += " — by " + pack.Author
	}
	fmt.Fprint(w, rich.Print("\n"+header, rich.Width()))
	if pack.Description != "" {
		fmt.Fprint(w, rich.Print("[dim]"+pack.Description+"[/dim]", rich.Width()))
	}

	t := &rich.Table{
		Columns: []rich.Column{
			{Header: "Plugin"},
			{Header: "Source"},
			{Header: "Pinned ref"},
			{Header: "Capabilities (declared)"},
		},
	}
	for _, rp := range resolved {
		caps := "(shown at install)"
		if len(rp.IndexCapabilities) > 0 {
			caps = strings.Join(rp.IndexCapabilities, ", ")
		}
		source := rp.Identifier
		if source == "" {
			source = "[red]unresolved: " + rp.ResolveError + "[/red]"
		}
		ref := rp.Entry.Ref
		if len(ref) > 12 {
			ref = ref[:12]
		}
		t.Rows = append(t.Rows, []string{rp.Entry.Display(), source, ref, caps})
	}
	fmt.Fprint(w, t.Render(rich.Width()))

	if len(pack.Config) > 0 {
		fmt.Fprint(w, rich.Print("[bold]Config seeds[/bold] (plugins.entries.<id>, non-secret):", rich.Width()))
		ids := make([]string, 0, len(pack.Config))
		for id := range pack.Config {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, pluginID := range ids {
			seed := pack.Config[pluginID]
			keys := make([]string, 0, len(seed))
			for k := range seed {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, key := range keys {
				line := fmt.Sprintf("  %s.%s = %s", pluginID, key, pyval.Repr(seed[key]))
				fmt.Fprint(w, rich.Print(line, rich.Width()))
			}
		}
	}
	if len(pack.Skills) > 0 {
		fmt.Fprint(w, rich.Print("[yellow]Pack lists skills (NOT auto-installed yet):[/yellow] "+strings.Join(pack.Skills, ", "), rich.Width()))
		fmt.Fprint(w, rich.Print("[dim]Install them manually, e.g. `hermes skills install <id>`.[/dim]", rich.Width()))
	}
	fmt.Fprint(w, rich.Print(fmt.Sprintf(
		"\n[dim]Installing a pack runs third-party code × %d plugins. Each plugin's declared capabilities still require individual consent after install — a pack never bulk-grants.[/dim]",
		len(resolved)), rich.Width()))
}
