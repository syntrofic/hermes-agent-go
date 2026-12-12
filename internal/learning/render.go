package learning

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/rich"
)

const Empty = "No learning yet — use Hermes a while and your learned skills and memories will start mapping out here."

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
func date(ts int64) string {
	if ts == 0 {
		return "unknown"
	}
	return time.Unix(ts, 0).UTC().Format("2 Jan 2006")
}
func glyph(n Node) string {
	if n.Kind == "memory" {
		return "◆"
	}
	return "●"
}
func styled(s, style string, colors bool) string {
	if !colors || s == "" {
		return s
	}
	return "\x1b[" + style + "m" + s + "\x1b[0m"
}
func (g Graph) List(color bool) string {
	nodes := append([]Node{}, g.Nodes...)
	sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Timestamp < nodes[j].Timestamp })
	if len(nodes) == 0 {
		return "No learning yet.\n"
	}
	var b strings.Builder
	for _, n := range nodes {
		fmt.Fprintf(&b, "%s  %s %s  %s\n", styled(clean(n.ID), "90", color), glyph(n), clean(n.Label), styled(date(n.Timestamp), "90", color))
	}
	return b.String()
}

type bucket struct {
	label string
	ts    int64
	nodes []Node
}

func bins(nodes []Node, low, high int64, limit int) []bucket {
	if low != high {
		for _, period := range [][2]string{{time.DateOnly, "2 Jan"}, {"2006-01", "Jan 2006"}, {"2006", "2006"}} {
			groups := map[string]*bucket{}
			var keys []string
			for _, node := range nodes {
				t := time.Unix(node.Timestamp, 0).UTC()
				key := t.Format(period[0])
				if groups[key] == nil {
					groups[key] = &bucket{label: t.Format(period[1]), ts: node.Timestamp}
					keys = append(keys, key)
				}
				groups[key].nodes = append(groups[key].nodes, node)
			}
			if len(keys) <= limit || period[0] == time.DateOnly && len(keys) <= 32 {
				sort.Strings(keys)
				out := make([]bucket, len(keys))
				for i, k := range keys {
					out[i] = *groups[k]
				}
				return out
			}
		}
	} else {
		nodes = append([]Node{}, nodes...)
		sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
		limit = min(limit, len(nodes))
	}
	out := make([]bucket, limit)
	for i := range out {
		if low == high {
			out[i].ts = int64(i)
			out[i].label = fmt.Sprintf("#%d", i+1)
		} else {
			out[i].ts = low + int64(float64(i)*float64(high-low)/float64(max(1, limit-1)))
			out[i].label = date(out[i].ts)
		}
	}
	for i, n := range nodes {
		ratio := float64(i) / float64(max(1, len(nodes)-1))
		if high > low {
			ratio = float64(n.Timestamp-low) / float64(high-low)
		}
		j := min(limit-1, int((0.06+0.94*ratio)*float64(limit)))
		out[j].nodes = append(out[j].nodes, n)
	}
	return out
}
func score(n Node) float64 {
	if n.Kind == "memory" {
		return 3.5 + float64(n.Timestamp)
	}
	s := 2*float64(n.Timestamp) + math.Sqrt(float64(max(n.UseCount, 0)))
	if n.Pinned {
		s += 2
	}
	return s
}
func even(f float64) int { return int(math.RoundToEven(f)) }

func colorCode(hex string) string {
	var r, g, b int
	if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b); err != nil {
		return "33"
	}
	return fmt.Sprintf("38;2;%d;%d;%d", r, g, b)
}

// Frame presents the same chart runs used by Ink as console text.
func (g Graph) Frame(width, height int, reveal float64, color bool) string {
	width = min(4096, max(40, width))
	height = min(4096, max(10, height))
	if len(g.Nodes) == 0 {
		return rich.Print(Empty, width)
	}
	if math.IsNaN(reveal) {
		reveal = 1
	}
	reveal = max(0, min(1, reveal))
	inner := width - 2
	c := g.chart(max(14, height-12))
	f := c.frame(inner, reveal)
	var b strings.Builder
	line := func(text string) { b.WriteString(text); b.WriteByte('\n') }
	line(styled("✦ Journey ", "1;33", color) + "· learned skills & memories over time")
	var legend []string
	for i, v := range c.legend {
		legend = append(legend, styled(v["glyph"].(string), []string{"33", "36"}[i], color)+" "+v["label"].(string))
	}
	line("  " + strings.Join(legend, "   "))
	legend = nil
	for _, v := range c.categories {
		legend = append(legend, styled(v["glyph"].(string), colorCode(v["color"].(string)), color)+" "+clean(v["label"].(string)))
	}
	if len(legend) > 0 {
		line("  " + strings.Join(legend, "  "))
	}
	line("")
	for _, row := range f["grid"].([]row) {
		b.WriteString("  ")
		for _, r := range row {
			code := map[string]string{"memory": "36", "skill": "33", "label": "37", "dim": "90"}[r[1].(string)]
			if len(r) > 3 && r[3] != nil {
				code = colorCode(r[3].(string))
			}
			b.WriteString(styled(r[0].(string), code, color && code != ""))
		}
		b.WriteByte('\n')
	}
	a, z := c.axis["start"], c.axis["end"]
	line("  " + a + strings.Repeat(" ", max(1, inner-len(a)-len(z))) + z)
	line(fmt.Sprintf("  ◷ %s   %d/%d revealed · %d%%", f["date"], f["visible"], len(g.Nodes), even(reveal*100)))
	labels := f["labels"].([]item)
	if len(labels) > 0 {
		line("")
		line("  charted signals")
	}
	for _, v := range labels {
		meta := v["meta"].(string)
		if utf8.RuneCountInString(meta) > 32 {
			meta = clip(meta, 29) + "…"
		}
		tone := "33"
		if v["style"] == "memory" {
			tone = "36"
		}
		line(fmt.Sprintf("  %s %s  %s", v["key"], styled(v["glyph"].(string)+" "+clean(v["label"].(string)), tone, color), styled(clean(meta), "90", color)))
	}
	for _, text := range c.summary {
		line("  " + text)
	}
	return b.String()
}
