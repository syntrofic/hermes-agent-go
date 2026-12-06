package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() {
	Register("hooks", cmdHooksBare)
	Register("hooks list", cmdHooksList)
	Register("hooks test", cmdHooksTest)
	Register("hooks revoke", cmdHooksRevoke)
	Register("hooks doctor", cmdHooksDoctor)
}

func cmdHooksBare(c *Ctx) int {
	fmt.Fprintln(c.Stdout, "Usage: hermes hooks {list|test|revoke|doctor}")
	fmt.Fprintln(c.Stdout, "Run 'hermes hooks --help' for details.")
	return 0
}

func loadHooksConfig(c *Ctx) (*pyval.Map, error) {
	return config.Load(home.ConfigPath())
}

func cmdHooksList(c *Ctx) int {
	cfg, err := loadHooksConfig(c)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	var specs []plugins.ShellHookSpec
	if hooks, ok := cfg.M["hooks"].(*pyval.Map); ok {
		specs = plugins.IterConfiguredHooksFromMap(hooks)
	}
	outbound := plugins.IterConfiguredOutbound(cfg)
	if len(specs) == 0 && len(outbound) == 0 {
		fmt.Fprintln(c.Stdout, plugins.HooksListEmptyBothMessage())
		return 0
	}
	if len(specs) == 0 {
		fmt.Fprintln(c.Stdout, plugins.HooksListNoShellMessage())
	} else {
		approved := plugins.AllowlistedPairs()
		fmt.Fprintln(c.Stdout, plugins.FormatShellHooksListHeader(len(specs)))
		fmt.Fprintln(c.Stdout)
		by := map[string][]plugins.ShellHookSpec{}
		for _, s := range specs {
			by[s.Event] = append(by[s.Event], s)
		}
		events := make([]string, 0, len(by))
		for e := range by {
			events = append(events, e)
		}
		sortHookEvents(events)
		for _, event := range events {
			fmt.Fprintf(c.Stdout, "  [%s]\n", event)
			for _, spec := range by[event] {
				ok := approved[[2]string{spec.Event, spec.Command}]
				fmt.Fprintln(c.Stdout, plugins.FormatShellHookListLine(spec, ok))
				if ok {
					entry := plugins.AllowlistEntryFor(spec.Event, spec.Command)
					if entry != nil {
						if at, _ := entry["approved_at"].(string); at != "" {
							fmt.Fprintf(c.Stdout, "      approved_at: %s\n", at)
							drift, at0, now := plugins.MtimeDrift(entry["script_mtime_at_approval"], plugins.ScriptMtimeISO(spec.Command))
							if drift == 1 {
								fmt.Fprintln(c.Stdout, plugins.HooksListMtimeDriftWarning(at0, now))
							}
						}
					}
				}
			}
			fmt.Fprintln(c.Stdout)
		}
	}
	if len(outbound) > 0 {
		fmt.Fprintln(c.Stdout, plugins.FormatOutboundWebhooksListHeader(len(outbound)))
		fmt.Fprintln(c.Stdout)
		for _, t := range outbound {
			fmt.Fprintln(c.Stdout, plugins.FormatOutboundWebhookListBlock(t))
		}
		fmt.Fprintln(c.Stdout)
	}
	return 0
}

func sortHookEvents(a []string) {
	for i := 0; i < len(a); i++ {
		for j := i + 1; j < len(a); j++ {
			if a[j] < a[i] {
				a[i], a[j] = a[j], a[i]
			}
		}
	}
}

func cmdHooksTest(c *Ctx) int {
	event := strArg(c, "event")
	if !plugins.IsValidHookName(event) {
		for _, line := range plugins.HooksTestUnknownEventLines(event) {
			fmt.Fprintln(c.Stdout, line)
		}
		return 0
	}
	payload := plugins.DefaultHookTestPayload(event)
	forTool := strArg(c, "for_tool")
	if forTool != "" {
		payload["tool_name"] = forTool
	}
	if pf := strArg(c, "payload_file"); pf != "" {
		b, err := os.ReadFile(pf)
		if err != nil {
			fmt.Fprintln(c.Stdout, plugins.PayloadFileReadErrorMessage(err.Error()))
			return 0
		}
		b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
		v, err := pyval.FromJSON(b)
		if err != nil {
			fmt.Fprintln(c.Stdout, plugins.PayloadFileReadErrorMessage(err.Error()))
			return 0
		}
		if m, ok := v.(*pyval.Map); ok {
			for _, k := range m.Keys {
				payload[k] = pyAny(m.M[k])
			}
		} else {
			fmt.Fprintln(c.Stdout, plugins.PayloadFileNotObjectWarning(pf))
		}
	}
	cfg, err := loadHooksConfig(c)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	var specs []plugins.ShellHookSpec
	if hooks, ok := cfg.M["hooks"].(*pyval.Map); ok {
		specs = plugins.IterConfiguredHooksFromMap(hooks)
	}
	specs = plugins.FilterShellHooksForTest(specs, event, forTool)
	if len(specs) == 0 {
		for _, line := range plugins.HooksTestNoneConfiguredMessage(event, forTool) {
			fmt.Fprintln(c.Stdout, line)
		}
		return 0
	}
	fmt.Fprintln(c.Stdout, plugins.HooksTestFiringHeader(len(specs), event))
	fmt.Fprintln(c.Stdout)
	for _, spec := range specs {
		fmt.Fprintf(c.Stdout, "  → %s\n", spec.Command)
		diag, parsed := plugins.RunOnce(spec, payload)
		for _, line := range plugins.FormatHooksTestRunResult(diag, parsed) {
			fmt.Fprintln(c.Stdout, line)
		}
		fmt.Fprintln(c.Stdout)
	}
	return 0
}

func pyAny(v any) any {
	switch x := v.(type) {
	case *pyval.Map:
		m := map[string]any{}
		for _, k := range x.Keys {
			m[k] = pyAny(x.M[k])
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = pyAny(e)
		}
		return out
	default:
		return x
	}
}

func cmdHooksRevoke(c *Ctx) int {
	command := strArg(c, "command")
	removed, err := plugins.RevokeAllowlistCommand(command)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if removed == 0 {
		fmt.Fprintln(c.Stdout, plugins.HooksRevokeNotFoundMessage(command))
		return 0
	}
	fmt.Fprintln(c.Stdout, plugins.HooksRevokeRemovedMessage(removed, command))
	fmt.Fprintln(c.Stdout, plugins.HooksRevokeNoteMessage())
	return 0
}

func cmdHooksDoctor(c *Ctx) int {
	cfg, err := loadHooksConfig(c)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	var specs []plugins.ShellHookSpec
	if hooks, ok := cfg.M["hooks"].(*pyval.Map); ok {
		specs = plugins.IterConfiguredHooksFromMap(hooks)
	}
	if len(specs) == 0 {
		fmt.Fprintln(c.Stdout, plugins.HooksDoctorNothingMessage())
		return 0
	}
	fmt.Fprintln(c.Stdout, plugins.HooksDoctorCheckingHeader(len(specs)))
	fmt.Fprintln(c.Stdout)
	problems := 0
	for _, spec := range specs {
		fmt.Fprintln(c.Stdout, plugins.HooksDoctorSpecHeader(spec))
		st := plugins.DoctorFixtureState{
			Executable:     plugins.ScriptIsExecutable(spec.Command),
			AllowlistEntry: plugins.AllowlistEntryFor(spec.Event, spec.Command),
			MtimeNow:       plugins.ScriptMtimeISO(spec.Command),
		}
		if st.AllowlistEntry != nil && st.Executable {
			diag, parsed := plugins.RunOnce(spec, plugins.DefaultHookTestPayload(spec.Event))
			st.Smoke = &diag
			st.SmokeParsed = parsed
		}
		lines, n := plugins.DoctorOneLines(spec, st)
		problems += n
		for _, line := range lines {
			fmt.Fprintln(c.Stdout, line)
		}
		fmt.Fprintln(c.Stdout)
	}
	fmt.Fprintln(c.Stdout, plugins.HooksDoctorSummary(problems))
	return 0
}
