package slash

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// /redraw, /statusbar (+ battery / indicator), /busy — official
// hermes_cli/cli_loops_mixin.py, cli_status_bar_mixin.py, cli_commands_mixin.py.

const (
	uiRedrawn        = "✓ UI redrawn"
	statusBarVisible = "Status bar visible"
	statusBarHidden  = "Status bar hidden"

	setSaved       = "✓ {label} set to '{value}' (saved to config)"
	setSessionOnly = "✓ {label} set to '{value}' (session only)"
	unknownArg     = "(._.) Unknown argument: {arg}"

	busyStatus    = "Busy input mode: {mode}"
	busyEnter     = "Enter while busy: {behavior}"
	busyUsage     = "Usage: /busy [queue|steer|interrupt|status]"
	busyLabel     = "Busy input mode"
	indStatus     = "Busy-indicator style: {style}"
	indUsage      = "Usage: /statusbar indicator [{styles}]"
	indUnknown    = "(._.) Unknown indicator style: {arg}"
	indLabel      = "Busy-indicator style"
	indNote       = "The TUI picks up the new style on its next render."
	battState     = "Battery indicator {state}{detail}"
	battNone      = "no battery detected on this machine"
	battCurrently = " — currently {reading}"
	// Official prints battery_usage through Rich markup, which swallows "[on|off|status]".
	battUsageRendered = "Usage: /statusbar battery "
	battOn            = "Battery indicator on{detail}"
	battOff           = "Battery indicator off"
	battNoneShown     = "no battery detected, so nothing will show here"
)

var busyShort = map[string]string{
	"queue":     "queues for next turn",
	"steer":     "steers into current run (after next tool call)",
	"interrupt": "redirects current run immediately",
}

var busyLong = map[string]string{
	"queue":     "Enter will queue follow-up input while Hermes is busy.",
	"steer":     "Enter will steer your message into the current run (after the next tool call).",
	"interrupt": "Enter will redirect the current run while Hermes is busy; /stop still cancels it.",
}

// IndicatorStyles is hermes_constants.INDICATOR_STYLES.
var IndicatorStyles = []string{"ascii", "emoji", "kaomoji", "unicode"}

// DefaultIndicatorStyle is hermes_constants.DEFAULT_INDICATOR_STYLE.
const DefaultIndicatorStyle = "kaomoji"

func fill(tmpl string, kv ...string) string {
	return strings.NewReplacer(kv...).Replace(tmpl)
}

// commandArg is _command_arg: everything after the command word, stripped.
func commandArg(raw string, lower bool) string {
	parts := splitN(strings.TrimSpace(raw), 2)
	if len(parts) < 2 {
		return ""
	}
	if lower {
		return strings.ToLower(parts[1])
	}
	return parts[1]
}

func lines(ls ...string) Result {
	return textResult(strings.Join(ls, "\n"))
}

// persistDisplayChoice is _persist_display_choice.
func (e *Env) persistDisplayChoice(key, value, label, note string) Result {
	if e.saveConfigValue(key, value) {
		return lines("  "+fill(setSaved, "{label}", label, "{value}", value), "  "+note)
	}
	return lines("  " + fill(setSessionOnly, "{label}", label, "{value}", value))
}

func cmdRedraw(_, _ string, env *Env) Result {
	if env.Redraw != nil {
		env.Redraw()
	}
	return textResult("  " + uiRedrawn)
}

func cmdStatusbar(_, raw string, env *Env) Result {
	parts := strings.Fields(raw)
	sub := ""
	if len(parts) > 1 {
		sub = strings.ToLower(parts[1])
	}
	if sub == "battery" || sub == "indicator" {
		rest := ""
		if p := splitN(raw, 3); len(p) > 2 {
			rest = p[2]
		}
		inner := strings.TrimSpace("/" + sub + " " + rest)
		if sub == "battery" {
			return env.battery(inner)
		}
		return env.indicator(inner)
	}
	env.StatusBarHidden = !env.StatusBarHidden
	if env.StatusBarHidden {
		return textResult("  " + statusBarHidden)
	}
	return textResult("  " + statusBarVisible)
}

// splitN is str.split(None, n-1): at most n fields, the last keeping inner whitespace.
func splitN(s string, n int) []string {
	var out []string
	rest := strings.TrimLeft(s, " \t\r\n\f\v")
	for len(out) < n-1 && rest != "" {
		i := strings.IndexAny(rest, " \t\r\n\f\v")
		if i < 0 {
			out = append(out, rest)
			rest = ""
			break
		}
		out = append(out, rest[:i])
		rest = strings.TrimLeft(rest[i:], " \t\r\n\f\v")
	}
	if rest != "" {
		out = append(out, strings.TrimRight(rest, " \t\r\n\f\v"))
	}
	return out
}

func (e *Env) battery(raw string) Result {
	parts := strings.Fields(raw)
	arg := ""
	if len(parts) > 1 {
		arg = strings.ToLower(strings.TrimSpace(parts[1]))
	}
	read := e.ReadBattery
	if read == nil {
		read = ReadBattery
	}
	reading := read()
	detail := func(none string) string {
		if reading.Available {
			return " — " + reading.Format()
		}
		return " — " + none
	}
	switch arg {
	case "status", "show":
		state := "off"
		if e.BatteryVisible {
			state = "on"
		}
		d := detail(battNone)
		if reading.Available {
			d = fill(battCurrently, "{reading}", reading.Format())
		}
		return textResult("  " + fill(battState, "{state}", state, "{detail}", d))
	}
	var target bool
	switch arg {
	case "on", "true", "yes":
		target = true
	case "off", "false", "no":
		target = false
	case "", "toggle":
		target = !e.BatteryVisible
	default:
		return textResult("  " + battUsageRendered)
	}
	e.BatteryVisible = target
	e.saveConfigValue("display.battery", target)
	if target {
		return textResult("  " + fill(battOn, "{detail}", detail(battNoneShown)))
	}
	return textResult("  " + battOff)
}

func (e *Env) indicator(raw string) Result {
	current := e.IndicatorStyle
	if current == "" {
		current = DefaultIndicatorStyle
	}
	arg := commandArg(raw, true)
	usage := "  " + fill(indUsage, "{styles}", strings.Join(IndicatorStyles, "|"))
	if arg == "" || arg == "status" {
		return lines("  "+fill(indStatus, "{style}", current), usage)
	}
	valid := false
	for _, s := range IndicatorStyles {
		valid = valid || s == arg
	}
	if !valid {
		return lines("  "+fill(indUnknown, "{arg}", arg), usage)
	}
	e.IndicatorStyle = arg
	return e.persistDisplayChoice("display.tui_status_indicator", arg, indLabel, indNote)
}

func cmdBusy(_, raw string, env *Env) Result {
	arg := commandArg(raw, true)
	usage := "  " + busyUsage
	mode := env.BusyInputMode
	if mode == "" {
		mode = "interrupt"
	}
	if arg == "" || arg == "status" {
		behaviorMode := mode
		if _, ok := busyShort[behaviorMode]; !ok {
			behaviorMode = "interrupt"
		}
		return lines("  "+fill(busyStatus, "{mode}", mode),
			"  "+fill(busyEnter, "{behavior}", busyShort[behaviorMode]), usage)
	}
	if _, ok := busyShort[arg]; !ok {
		return lines("  "+fill(unknownArg, "{arg}", arg), usage)
	}
	env.BusyInputMode = arg
	return env.persistDisplayChoice("display.busy_input_mode", arg, busyLabel, busyLong[arg])
}

// BusyInputModeFromConfig is cli_modern_layout.busy_input_mode_from_config plus the
// HermesCLI init clamp (anything but queue/steer → interrupt).
func BusyInputModeFromConfig(v any, set bool) string {
	s := ""
	if set && v != nil {
		s = strings.ToLower(strings.TrimSpace(pyval.Str(v)))
	}
	if s == "queue" || s == "steer" {
		return s
	}
	return "interrupt"
}

// StatusBarVisibleFromDisplay is cli._status_bar_visible_from_display_config.
// statusbar falls back to tui_statusbar, then "top".
func StatusBarVisibleFromDisplay(statusbar any, set bool) bool {
	if !set {
		return true
	}
	switch v := statusbar.(type) {
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "0", "false", "hidden", "no", "off":
			return false
		}
		return true
	case bool:
		return v
	}
	return true
}
