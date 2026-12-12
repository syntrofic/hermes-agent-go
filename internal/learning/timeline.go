package learning

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type item = map[string]any
type run = []any
type row = []run
type chart struct {
	lo, hi             int64
	g                  Graph
	buckets            []bucket
	categories, legend []item
	summary            []string
	colors             map[string]string
	axis               map[string]string
}

func smooth(x float64) float64 { x = min(1, max(0, x)); return x * x * (3 - 2*x) }
func ink(x float64) float64 {
	const lo, mid, hi, split float64 = .42, .74, .95, .52
	if x <= split {
		return lo + (float64(mid)-lo)*smooth(x/split)
	}
	return mid + (float64(hi)-mid)*smooth((x-split)/(1-split))
}
func categoryColor(i int) string {
	hue := math.Mod(float64(i)*137.508, 360)
	c := (1 - math.Abs(2*.62-1)) * .55
	x := c * (1 - math.Abs(math.Mod(hue/60, 2)-1))
	m := .62 - c/2
	rgb := [6][3]float64{{c, x, 0}, {x, c, 0}, {0, c, x}, {0, x, c}, {x, 0, c}, {c, 0, x}}[int(hue/60)]
	return fmt.Sprintf("#%02X%02X%02X", even((rgb[0]+m)*255), even((rgb[1]+m)*255), even((rgb[2]+m)*255))
}
func card(n Node) item {
	meta := n.Category + " · " + date(n.Timestamp)
	style := "skill"
	if n.Kind == "memory" {
		style = "memory"
		if n.Source == "profile" {
			meta = "profile " + meta
		}
	} else {
		if n.UseCount > 0 {
			meta += fmt.Sprintf(" · x%d", n.UseCount)
		}
		if n.Pinned {
			meta += " · pinned"
		}
	}
	name := strings.TrimSpace(n.Label)
	if name == "" {
		name = n.ID
	}
	if utf8.RuneCountInString(name) > 26 {
		name = strings.TrimSpace(clip(name, 23)) + "…"
	}
	return item{"glyph": glyph(n), "label": name, "meta": meta, "style": style}
}
func (r bucket) details() (int, string, Node) {
	count := 0
	var hero Node
	cats := map[string]int{}
	for j, n := range r.nodes {
		if n.Kind == "skill" {
			count++
			cats[n.Category]++
		}
		if j == 0 || score(n) > score(hero) {
			hero = n
		}
	}
	dominant := ""
	for _, n := range r.nodes {
		if n.Kind == "skill" && cats[n.Category] > cats[dominant] {
			dominant = n.Category
		}
	}
	return count, dominant, hero
}

func (g Graph) chart(rows int) chart {
	mem := len(g.Memory)
	skills := len(g.Nodes) - mem
	c := chart{g: g, axis: map[string]string{"start": "oldest", "end": "now"}, colors: map[string]string{}, categories: []item{},
		legend:  []item{{"glyph": "●", "style": "skill", "label": fmt.Sprintf("skills (%d)", skills)}, {"glyph": "◆", "style": "memory", "label": fmt.Sprintf("memories (%d)", mem)}},
		summary: []string{fmt.Sprintf("%d learned skills · %d memories · %v skill links", skills, mem, g.Stats["related_edges"])}}
	if len(g.Nodes) == 0 {
		return c
	}
	c.lo, c.hi = g.Nodes[0].Timestamp, g.Nodes[0].Timestamp
	days := []string{}
	counts := map[string]int{}
	for _, n := range g.Nodes {
		c.lo = min(c.lo, n.Timestamp)
		c.hi = max(c.hi, n.Timestamp)
		day := time.Unix(n.Timestamp, 0).UTC().Format(time.DateOnly)
		if counts[day] == 0 {
			days = append(days, day)
		}
		counts[day]++
	}
	if c.lo != c.hi {
		c.axis["start"] = date(c.lo)
		c.axis["end"] = date(c.hi)
	}
	best := days[0]
	for _, day := range days {
		if counts[day] > counts[best] {
			best = day
		}
	}
	busy, _ := time.Parse(time.DateOnly, best)
	extra := ""
	if num, ok := g.Stats["memory_skill_edges"].(int); ok && num > 0 {
		extra = fmt.Sprintf("%d memory↔skill links · ", num)
	}
	c.summary = append(c.summary, fmt.Sprintf("%sbusiest day %s · %d learned", extra, busy.Format("2 Jan"), counts[best]))
	for _, cat := range g.Clusters {
		if cat.Category == "memory" {
			continue
		}
		tone := categoryColor(len(c.colors))
		c.colors[cat.Category] = tone
		if len(c.categories) < 4 {
			c.categories = append(c.categories, item{"glyph": "●", "color": tone, "label": fmt.Sprintf("%s (%d)", cat.Category, cat.Count)})
		}
	}
	if len(c.colors) > 4 {
		c.categories = append(c.categories, item{"glyph": "·", "color": "", "label": fmt.Sprintf("+%d", len(c.colors)-4)})
	}
	c.buckets = bins(g.Nodes, c.lo, c.hi, max(4, rows-3))
	return c
}

func (c chart) tree() []item {
	out := []item{}
	nMem := len(c.g.Memory)
	bodies := map[string]string{}
	for i, m := range c.g.Memory {
		bodies[c.g.Nodes[len(c.g.Nodes)-nMem+i].ID] = m.Body
	}
	for idx, b := range c.buckets {
		skills, cat, _ := b.details()
		var category, tone any
		if cat != "" {
			category = cat
			tone = c.colors[cat]
		}
		ordered := append([]Node{}, b.nodes...)
		sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Timestamp < ordered[j].Timestamp })
		nodes := []item{}
		for _, n := range ordered {
			row := card(n)
			row["id"] = n.ID
			row["fullLabel"] = strings.TrimSpace(n.Label)
			if row["fullLabel"] == "" {
				row["fullLabel"] = n.ID
			}
			row["body"] = bodies[n.ID]
			nodes = append(nodes, row)
		}
		out = append(out, item{"index": idx, "label": b.label, "date": date(b.ts), "skills": skills, "memories": len(b.nodes) - skills, "total": len(b.nodes), "category": category, "color": tone, "nodes": nodes})
	}
	return out
}

func (c chart) frame(cols int, reveal float64) item {
	cols = max(44, cols)
	if len(c.buckets) == 0 {
		return item{"grid": []row{{{"no learning yet — keep using Hermes and it maps out here", "dim", .7}}}, "date": "", "reveal": reveal, "visible": 0, "labels": []item{}}
	}
	maxTotal, labelW := 1, 0
	for _, b := range c.buckets {
		labelW = max(labelW, min(9, len(b.label)))
		maxTotal = max(maxTotal, len(b.nodes))
	}
	barW := max(14, cols-labelW-16)
	traj := []rune(strings.Repeat(" ", max(12, cols-labelW-13)))
	visible := int(math.Ceil(reveal * float64(len(c.buckets))))
	labels := []item{}
	grid := []row{}
	acc, last := 0, 0
	for i, b := range c.buckets {
		if i >= visible {
			grid = append(grid, row{})
			continue
		}
		total := len(b.nodes)
		n, cat, hero := b.details()
		alpha := ink(1)
		if c.hi > c.lo {
			alpha = ink(.06 + .94*float64(b.ts-c.lo)/float64(c.hi-c.lo))
		}
		bar, sk := 0, 0
		if total > 0 {
			bar = max(1, even(float64(total)/float64(maxTotal)*float64(barW)))
		}
		if n > 0 {
			sk = max(1, even(float64(n)/float64(total)*float64(bar)))
		}
		if n < total && sk == bar && bar > 1 {
			sk--
		}
		mem := bar - sk
		r := row{{fmt.Sprintf("%*s ", labelW, b.label), "label", alpha}, {"│ ", "dim", .55}}
		if total > 0 && len(labels) < 6 {
			k := strconv.Itoa(len(labels) + 1)
			label := card(hero)
			label["key"] = k
			label["alpha"] = math.RoundToEven(alpha*1000) / 1000
			labels = append(labels, label)
			r = append(r, run{k, "label", .95})
		} else if n > 0 {
			r = append(r, run{"✦", "skill", alpha, c.colors[cat]})
		} else if total > 0 {
			r = append(r, run{"◆", "memory", alpha, nil})
		}
		if sk > 0 {
			r = append(r, run{strings.Repeat("━", sk), "skill", alpha, c.colors[cat]})
		}
		if mem > 0 {
			s := "◆"
			if mem > 1 {
				s += strings.Repeat("━", mem-2) + "◆"
			}
			r = append(r, run{s, "memory", max(.65, alpha)})
		}
		if bar < barW {
			r = append(r, run{strings.Repeat(" ", barW-bar), "bg", 1.})
		}
		r = append(r, run{"  ", "bg", 1.}, run{strconv.Itoa(n), "skill", max(.72, alpha)})
		if total > n {
			r = append(r, run{"+", "dim", .6}, run{strconv.Itoa(total - n), "memory", max(.72, alpha)})
		}
		if i == visible-1 {
			r = append(r, run{"  ◀ now", "label", .9})
		} else if total == maxTotal && total > 1 {
			r = append(r, run{"  ☄ peak", "label", .75})
		}
		grid = append(grid, r)
		acc += total
		p := even(float64(acc) / float64(len(c.g.Nodes)) * float64(len(traj)-1))
		for x := last; x <= p; x++ {
			if traj[x] == ' ' {
				traj[x] = '·'
			}
		}
		traj[p] = '✦'
		last = p
	}
	grid = append(grid, row{{strings.Repeat(" ", labelW+2), "bg", 1.}, {"trajectory ", "label", .55}, {string(traj), "skill", .48}})
	at := "unknown"
	if c.lo != c.hi {
		at = date(int64(math.RoundToEven(float64(c.lo) + reveal*float64(c.hi-c.lo))))
	}
	return item{"grid": grid, "labels": labels, "date": at, "visible": acc, "reveal": reveal}
}

func (g Graph) Frames(cols, rows, count int) item {
	cols = min(4096, max(20, cols))
	rows = min(1024, max(10, rows))
	count = min(240, max(2, count))
	c := g.chart(max(14, rows))
	tree := c
	if rows < 14 && len(g.Nodes) > 0 {
		tree.buckets = bins(g.Nodes, c.lo, c.hi, max(4, rows-3))
	}
	frames := make([]item, count)
	for i := range frames {
		frames[i] = c.frame(cols, float64(i)/float64(count-1))
	}
	return item{"frames": frames, "legend": c.legend, "categories": c.categories, "buckets": tree.tree(), "summary": c.summary, "axis": c.axis, "count": len(g.Nodes), "cols": cols, "rows": rows}
}
