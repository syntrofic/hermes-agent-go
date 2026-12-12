package diagnostics

import (
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/logs"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

func toolsetNames(raw *pyval.Map) string {
	values, ok := raw.M["toolsets"].([]any)
	if !ok {
		return "(default)"
	}
	names := []string{}
	custom := 0
	for _, item := range values {
		name, ok := item.(string)
		if _, known := toolsets.Data.Toolsets[name]; ok && known {
			names = append(names, name)
		} else {
			custom++
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if custom > 0 {
		names = append(names, fmt.Sprintf("+%d custom", custom))
	}
	return or(strings.Join(names, ", "), "none")
}
func platformNames() string {
	var names []string
	for _, p := range gateway.ConfiguredPlatforms() {
		if p.Configured && p.Enabled {
			names = append(names, p.Name)
		}
	}
	slices.Sort(names)
	return or(strings.Join(names, ", "), "none")
}
func configShape(raw, schema *pyval.Map, depth int) []string {
	var out []string
	keys := slices.Clone(raw.Keys)
	slices.Sort(keys)
	indent := strings.Repeat("  ", depth+1)
	unknown := 0
	for _, key := range keys {
		def, known := schema.Get(key)
		if !known {
			unknown++
			continue
		}
		label := indent + key
		switch x := raw.M[key].(type) {
		case *pyval.Map:
			if nested, ok := def.(*pyval.Map); ok && len(nested.Keys) > 0 && depth < 2 {
				out = append(out, label+":")
				out = append(out, configShape(x, nested, depth+1)...)
			} else {
				out = append(out, fmt.Sprintf("%s: {%d entries}", label, len(x.Keys)))
			}
		case []any:
			out = append(out, fmt.Sprintf("%s: [%d items]", label, len(x)))
		default:
			out = append(out, label)
		}
	}
	if unknown > 0 {
		out = append(out, fmt.Sprintf("%s(+%d other keys)", indent, unknown))
	}
	return out
}

var (
	logLine   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[ T][\d:,.]+\s+(WARNING|ERROR|CRITICAL)(?: \[[^\]]*\])?\s+([A-Za-z_][\w.]{0,80}):`)
	exception = regexp.MustCompile(`\b((?:[a-z_][a-z0-9_]*\.){0,4}[A-Z][A-Za-z0-9]{0,60}(?:Error|Exception|Timeout))\b`)
	traceTail = regexp.MustCompile(`^(?:[a-z_][a-z0-9_]*\.){0,4}[A-Z]\w*(?:Error|Exception|Timeout)\b`)
	httpCode  = regexp.MustCompile(`(?i)\b(?:HTTP|status(?:_code)?|error code)[\s:=]+([1-5]\d\d)\b`)
)

func loggerName(text string) string {
	// Never look up a path derived from a log entry on the user's machine.
	// Only a module in the pinned table can contribute a label.
	for name := text; name != ""; {
		if _, ok := slices.BinarySearch(Catalog.Modules, name); ok {
			if name == text {
				return name
			}
			return name + ".*"
		}
		i := strings.LastIndexByte(name, '.')
		if i < 0 {
			break
		}
		name = name[:i]
	}
	return "(other)"
}
func exceptionName(token string) string {
	if _, ok := slices.BinarySearch(Catalog.Exceptions, token); ok {
		return token
	}
	if i := strings.LastIndexByte(token, '.'); i >= 0 {
		short := token[i+1:]
		if _, ok := slices.BinarySearch(Catalog.Exceptions, short); ok {
			return short
		}
	}
	return "(other)"
}

type counter struct {
	keys   []string
	counts map[string]int
}

func (c *counter) add(name string) {
	if c.counts == nil {
		c.counts = map[string]int{}
	}
	if c.counts[name] == 0 {
		c.keys = append(c.keys, name)
	}
	c.counts[name]++
}
func (c *counter) rows(format string, top bool) []string {
	if len(c.keys) == 0 {
		return []string{"  none"}
	}
	keys := slices.Clone(c.keys)
	if top {
		slices.SortStableFunc(keys, func(a, b string) int { return c.counts[b] - c.counts[a] })
		keys = keys[:min(len(keys), 20)]
	} else {
		slices.Sort(keys)
	}
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = fmt.Sprintf(format, k, c.counts[k])
	}
	return out
}
func logSection(lines int) []string {
	out := []string{"", "logs (counts from the recent tail; no line text):"}
	var sources, exceptions, codes counter
	scrub := scrubber(true)
	for _, name := range Catalog.LogNames {
		part := captureLog(name, lines, scrub)
		label := fmt.Sprintf("  %-28s ", logs.Files[name])
		if !part.present {
			out = append(out, label+"absent or empty")
			continue
		}
		var rows []string
		if part.tail != "" {
			rows = strings.Split(part.tail, "\n")
		}
		levels := map[string]int{}
		for _, line := range rows {
			if match := logLine.FindStringSubmatch(line); len(match) > 0 {
				levels[match[1]]++
				sources.add(fmt.Sprintf("%-8s %s", match[1], loggerName(match[2])))
			} else if !traceTail.MatchString(line) {
				continue
			}
			seen := map[string]bool{}
			for _, token := range exception.FindAllString(line, -1) {
				key := exceptionName(token)
				if !seen[key] {
					exceptions.add(key)
					seen[key] = true
				}
			}
			for _, m := range httpCode.FindAllStringSubmatch(line, -1) {
				if !seen[m[1]] {
					codes.add(m[1])
					seen[m[1]] = true
				}
			}
		}
		var stats []string
		for _, level := range []string{"WARNING", "ERROR", "CRITICAL"} {
			if n := levels[level]; n > 0 {
				stats = append(stats, fmt.Sprintf("%s %d", level, n))
			}
		}
		out = append(out, fmt.Sprintf("%s%d lines scanned; %s", label, len(rows), or(strings.Join(stats, ", "), "no warnings/errors")))
	}
	out = append(out, "", "warnings/errors by logger:")
	out = append(out, sources.rows("  %-57s x%d", true)...)
	out = append(out, "", "exception classes (lines mentioning):")
	out = append(out, exceptions.rows("  %-56s x%d", true)...)
	out = append(out, "", "http status codes (lines mentioning):")
	out = append(out, codes.rows("  %s  x%d", false)...)
	return out
}

// PublicSummary is built separately from Dump and Collect. Their free text
// must never be passed to a public service, including with --no-redact.
func PublicSummary(lines int) string {
	raw, e := config.LoadUser(home.ConfigPath())
	if e != nil {
		raw = pyval.NewMap()
	}
	out := []string{
		"--- hermes debug summary ---",
		"hermes:        " + version.Version,
		"go:            " + runtime.Version(),
		"os:            " + system(),
		"install_kind:  binary",
		"platforms:     " + platformNames(),
		"toolsets:      " + toolsetNames(raw),
		"", "config.yaml keys (no values):",
	}
	shape := configShape(raw, config.Defaults(), 0)
	if len(shape) == 0 {
		shape = []string{"  (empty or missing)"}
	}
	out = append(out, shape...)
	out = append(out, logSection(lines)...)
	return Catalog.Summary + strings.Join(append(out, "--- end summary ---"), "\n") + "\n"
}
