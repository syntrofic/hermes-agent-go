// Package rich renders the subset of Python rich (as pinned in the official v0.23.6 venv) that
// hermes CLI commands print through: console markup, word wrapping at the console width, and
// Table with the default HEAVY_HEAD box. Output matches rich on a non-terminal stdout (no
// styles); on a colour terminal styles become basic SGR codes.
package rich

import (
	_ "embed"
	"encoding/json"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/config"
)

//go:embed cells.json
var cellsJSON []byte

var cellTable struct {
	Widths       [][3]int `json:"widths"`
	NarrowToWide []int    `json:"narrow_to_wide"`
}

func init() {
	if err := json.Unmarshal(cellsJSON, &cellTable); err != nil {
		panic(err)
	}
}

func charCells(r rune) int {
	c := int(r)
	if (c != 0 && c < 32) || (c >= 0x7f && c < 0xa0) {
		return 0
	}
	t := cellTable.Widths
	if c > t[len(t)-1][1] {
		return 1
	}
	i := sort.Search(len(t), func(i int) bool { return t[i][1] >= c })
	if i < len(t) && t[i][0] <= c {
		return t[i][2]
	}
	return 1
}

// CellLen is rich.cells.cell_len.
func CellLen(s string) int {
	if !strings.ContainsAny(s, "\u200d\ufe0f") {
		n := 0
		for _, r := range s {
			n += charCells(r)
		}
		return n
	}
	total := 0
	var last rune = -1
	for _, r := range s {
		switch r {
		case '\u200d':
		case '\ufe0f':
			if last >= 0 {
				i := sort.SearchInts(cellTable.NarrowToWide, int(last))
				if i < len(cellTable.NarrowToWide) && cellTable.NarrowToWide[i] == int(last) {
					total++
				}
				last = -1
			}
		default:
			if w := charCells(r); w > 0 {
				last = r
				total += w
			}
		}
	}
	return total
}

// Width is the console width rich picks: the terminal size on a TTY, else $COLUMNS, else 80.
func Width() int {
	if config.UseColor() || isTTY() {
		if w := termWidth(); w > 0 {
			return w
		}
	}
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("COLUMNS"))); err == nil && n > 0 {
		return n
	}
	return 80
}

// Span is a run of text with a rich style string ("" = none).
type Span struct {
	Text  string
	Style string
}

var reTags = regexp.MustCompile(`((\\*)\[([a-z#/@][^\[]*?)])`)

// Markup parses rich console markup into styled spans (rich.markup.render, emoji codes not
// replaced). Unbalanced closing tags are ignored instead of raising MarkupError.
func Markup(m string) []Span {
	var out []Span
	var stack []string
	style := func() string { return strings.Join(stack, " ") }
	emit := func(t string) {
		if t != "" {
			out = append(out, Span{Text: t, Style: style()})
		}
	}
	pos := 0
	for _, loc := range reTags.FindAllStringSubmatchIndex(m, -1) {
		start, end := loc[0], loc[1]
		escapes := m[loc[4]:loc[5]]
		tag := m[loc[6]:loc[7]]
		if start > pos {
			emit(strings.ReplaceAll(m[pos:start], `\[`, "["))
		}
		if escapes != "" {
			bs, esc := len(escapes)/2, len(escapes)%2
			if bs > 0 {
				emit(strings.Repeat(`\`, bs))
			}
			if esc == 1 {
				emit(m[loc[2]+len(escapes) : loc[3]])
				pos = end
				continue
			}
		}
		if strings.HasPrefix(tag, "/") {
			name := strings.TrimSpace(tag[1:])
			if name == "" {
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			} else {
				for i := len(stack) - 1; i >= 0; i-- {
					if stack[i] == name {
						stack = append(stack[:i:i], stack[i+1:]...)
						break
					}
				}
			}
		} else {
			stack = append(stack, tag)
		}
		pos = end
	}
	if pos < len(m) {
		emit(strings.ReplaceAll(m[pos:], `\[`, "["))
	}
	return out
}

// PlainMarkup is the text of m with markup removed.
func PlainMarkup(m string) string {
	var b strings.Builder
	for _, s := range Markup(m) {
		b.WriteString(s.Text)
	}
	return b.String()
}

var sgr = map[string]string{
	"bold": "1", "dim": "2", "italic": "3", "underline": "4", "reverse": "7", "strike": "9",
	"black": "30", "red": "31", "green": "32", "yellow": "33", "blue": "34", "magenta": "35", "cyan": "36", "white": "37",
	"bright_black": "90", "bright_red": "91", "bright_green": "92", "bright_yellow": "93", "bright_blue": "94",
	"bright_magenta": "95", "bright_cyan": "96", "bright_white": "97",
}

func styled(text, style string) string {
	if style == "" || !config.UseColor() {
		return text
	}
	var codes []string
	for _, w := range strings.Fields(style) {
		if c, ok := sgr[w]; ok {
			codes = append(codes, c)
		}
	}
	if len(codes) == 0 {
		return text
	}
	return "\x1b[" + strings.Join(codes, ";") + "m" + text + "\x1b[0m"
}

// styledRun is plain text with per-rune styles, so wrapping can cut through spans.
type styledRun struct {
	runes  []rune
	styles []string
}

func runOf(spans []Span) styledRun {
	var r styledRun
	for _, s := range spans {
		for _, c := range s.Text {
			r.runes = append(r.runes, c)
			r.styles = append(r.styles, s.Style)
		}
	}
	return r
}

func (r styledRun) slice(a, b int) styledRun {
	return styledRun{runes: r.runes[a:b], styles: r.styles[a:b]}
}

func (r styledRun) render() string {
	var b strings.Builder
	i := 0
	for i < len(r.runes) {
		j := i
		for j < len(r.runes) && r.styles[j] == r.styles[i] {
			j++
		}
		b.WriteString(styled(string(r.runes[i:j]), r.styles[i]))
		i = j
	}
	return b.String()
}

func (r styledRun) plain() string { return string(r.runes) }

var reWord = regexp.MustCompile(`\s*\S+\s*`)

// divideLine is rich._wrap.divide_line: rune offsets to break at. With fold=false a word
// wider than the line gets a line of its own instead of being chopped.
func divideLine(text []rune, width int, fold bool) []int {
	var breaks []int
	s := string(text)
	offset := 0
	// map byte offsets to rune offsets
	byteToRune := make(map[int]int, len(text)+1)
	bi := 0
	for ri, c := range text {
		byteToRune[bi] = ri
		bi += len(string(c))
	}
	byteToRune[bi] = len(text)
	for _, loc := range reWord.FindAllStringIndex(s, -1) {
		start := byteToRune[loc[0]]
		word := s[loc[0]:loc[1]]
		wl := CellLen(strings.TrimRight(word, " \t\n\r\f\v"))
		remaining := width - offset
		if remaining >= wl {
			offset += CellLen(word)
			continue
		}
		if wl > width && !fold {
			if start > 0 {
				breaks = append(breaks, start)
			}
			offset = CellLen(word)
		} else if wl > width {
			chunks := chopCells([]rune(word), width)
			for i, ch := range chunks {
				if start > 0 {
					breaks = append(breaks, start)
				}
				if i == len(chunks)-1 {
					offset = CellLen(string(ch))
				} else {
					start += len(ch)
				}
			}
		} else if offset > 0 && start > 0 {
			breaks = append(breaks, start)
			offset = CellLen(word)
		}
	}
	return breaks
}

func chopCells(text []rune, width int) [][]rune {
	var out [][]rune
	var cur []rune
	n := 0
	for _, c := range text {
		w := charCells(c)
		if n+w > width && len(cur) > 0 {
			out = append(out, cur)
			cur, n = nil, 0
		}
		cur = append(cur, c)
		n += w
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// wrapRun is Text.wrap for one logical text: split on '\n', divide each line at width.
func wrapRun(r styledRun, width int) []styledRun { return wrapRunOverflow(r, width, "fold") }

// wrapRunOverflow is Text.wrap with an overflow method: "fold" chops long words,
// "ellipsis" keeps them whole and truncates the line to width-1 cells plus "…".
func wrapRunOverflow(r styledRun, width int, overflow string) []styledRun {
	var out []styledRun
	start := 0
	for i := 0; i <= len(r.runes); i++ {
		if i < len(r.runes) && r.runes[i] != '\n' {
			continue
		}
		line := r.slice(start, i)
		prev := 0
		var parts []styledRun
		for _, b := range divideLine(line.runes, width, overflow == "fold") {
			parts = append(parts, line.slice(prev, b))
			prev = b
		}
		parts = append(parts, line.slice(prev, len(line.runes)))
		for _, p := range parts {
			// Text.wrap: every divided line is rstrip_end(width)'d, then truncated.
			p = rstripEnd(p, width)
			if overflow == "ellipsis" {
				p = truncateEllipsis(p, width)
			}
			out = append(out, p)
		}
		start = i + 1
	}
	return out
}

// rstripEnd is Text.rstrip_end: drop trailing whitespace that sticks out past width.
func rstripEnd(r styledRun, width int) styledRun {
	over := CellLen(r.plain()) - width
	if over <= 0 {
		return r
	}
	n := len(r.runes)
	for n > 0 && over > 0 && unicode.IsSpace(r.runes[n-1]) {
		n--
		over--
	}
	return r.slice(0, n)
}

// truncateEllipsis is Text.truncate(width, overflow="ellipsis").
func truncateEllipsis(r styledRun, width int) styledRun {
	if CellLen(r.plain()) <= width {
		return r
	}
	n, cells := 0, 0
	for n < len(r.runes) && cells+charCells(r.runes[n]) <= width-1 {
		cells += charCells(r.runes[n])
		n++
	}
	out := r.slice(0, n)
	st := ""
	if n > 0 {
		st = r.styles[n-1]
	}
	pad := width - 1 - cells
	for i := 0; i < pad; i++ {
		out.runes = append(append([]rune{}, out.runes...), ' ')
		out.styles = append(append([]string{}, out.styles...), st)
	}
	out.runes = append(append([]rune{}, out.runes...), '…')
	out.styles = append(append([]string{}, out.styles...), st)
	return out
}

// Print renders markup the way Console.print does on a fresh line: wrapped at width,
// justify "default" (wrapped lines keep their trailing space), one '\n' after the last line.
func Print(markup string, width int) string {
	r := runOf(Markup(expandTabs(markup)))
	var b strings.Builder
	for _, l := range wrapRun(r, width) {
		b.WriteString(l.render())
		b.WriteString("\n")
	}
	return b.String()
}

func expandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := 0
	for _, c := range s {
		switch c {
		case '\t':
			n := 8 - col%8
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case '\n':
			b.WriteRune(c)
			col = 0
		default:
			b.WriteRune(c)
			col += charCells(c)
		}
	}
	return b.String()
}

// Column is a Table column.
type Column struct {
	Header   string
	Justify  string // "left" (default), "right", "center"
	Style    string
	NoWrap   bool
	Overflow string // ""/"ellipsis" (default), "fold"
	Width    int    // fixed rich width (content cells; +2 padding applied like rich)
	MaxWidth int    // rich max_width on the column
}

// Table is rich.table.Table with defaults (box HEAVY_HEAD, show_header, show_edge, padding 0/1,
// expand False).
type Table struct {
	Title   string
	Columns []Column
	Rows    [][]string // cell markup
}

func measure(r styledRun) (int, int) {
	minW, maxW := 0, 0
	for _, line := range strings.Split(r.plain(), "\n") {
		if w := CellLen(line); w > maxW {
			maxW = w
		}
		for _, loc := range reWord.FindAllStringIndex(line, -1) {
			if w := CellLen(strings.TrimRight(line[loc[0]:loc[1]], " \t")); w > minW {
				minW = w
			}
		}
	}
	return minW, maxW
}

func pyRound(x float64) int {
	return int(math.RoundToEven(x))
}

func ratioReduce(total int, ratios, maximums, values []int) []int {
	rs := make([]int, len(ratios))
	totalRatio := 0
	for i := range ratios {
		if maximums[i] != 0 {
			rs[i] = ratios[i]
		}
		totalRatio += rs[i]
	}
	if totalRatio == 0 {
		return append([]int(nil), values...)
	}
	remaining := total
	out := make([]int, len(values))
	for i := range values {
		if rs[i] != 0 && totalRatio > 0 {
			d := pyRound(float64(rs[i]) * float64(remaining) / float64(totalRatio))
			if maximums[i] < d {
				d = maximums[i]
			}
			out[i] = values[i] - d
			remaining -= d
			totalRatio -= rs[i]
		} else {
			out[i] = values[i]
		}
	}
	return out
}

func sum(xs []int) int {
	n := 0
	for _, x := range xs {
		n += x
	}
	return n
}

func collapseWidths(widths []int, wrapable []bool, maxWidth int) []int {
	total := sum(widths)
	excess := total - maxWidth
	any := false
	for _, w := range wrapable {
		any = any || w
	}
	if !any {
		return widths
	}
	for total > 0 && excess > 0 {
		maxCol := 0
		for i, w := range widths {
			if wrapable[i] && w > maxCol {
				maxCol = w
			}
		}
		second := 0
		for i, w := range widths {
			if wrapable[i] && w != maxCol && w > second {
				second = w
			}
		}
		diff := maxCol - second
		ratios := make([]int, len(widths))
		anyR := false
		for i, w := range widths {
			if w == maxCol && wrapable[i] {
				ratios[i] = 1
				anyR = true
			}
		}
		if !anyR || diff == 0 {
			break
		}
		red := excess
		if diff < red {
			red = diff
		}
		maxReduce := make([]int, len(widths))
		for i := range maxReduce {
			maxReduce[i] = red
		}
		widths = ratioReduce(excess, ratios, maxReduce, widths)
		total = sum(widths)
		excess = total - maxWidth
	}
	return widths
}

func justify(r styledRun, width int, how string) styledRun {
	// rich Text.justify: rstrip for left/center/right, then pad.
	n := len(r.runes)
	for n > 0 && r.runes[n-1] == ' ' {
		n--
	}
	r = r.slice(0, n)
	w := CellLen(r.plain())
	pad := width - w
	if pad < 0 {
		pad = 0
	}
	sp := func(k int) styledRun {
		return styledRun{runes: []rune(strings.Repeat(" ", k)), styles: make([]string, k)}
	}
	cat := func(a, b styledRun) styledRun {
		return styledRun{runes: append(append([]rune{}, a.runes...), b.runes...), styles: append(append([]string{}, a.styles...), b.styles...)}
	}
	switch how {
	case "right":
		return cat(sp(pad), r)
	case "center":
		left := pad / 2
		return cat(cat(sp(left), r), sp(pad-left))
	}
	return cat(r, sp(pad))
}

func withStyle(r styledRun, style string) styledRun {
	if style == "" {
		return r
	}
	out := styledRun{runes: r.runes, styles: make([]string, len(r.styles))}
	for i, s := range r.styles {
		out.styles[i] = strings.TrimSpace(style + " " + s)
	}
	return out
}

// Render renders the table at console width maxWidth.
func (t *Table) Render(maxWidth int) string {
	nc := len(t.Columns)
	cells := make([][]styledRun, nc) // per column: header then rows
	for ci, c := range t.Columns {
		cells[ci] = append(cells[ci], withStyle(runOf(Markup(c.Header)), "bold"))
		for _, row := range t.Rows {
			v := ""
			if ci < len(row) {
				v = row[ci]
			}
			cells[ci] = append(cells[ci], withStyle(runOf(Markup(expandTabs(v))), c.Style))
		}
	}
	extra := 2 + nc - 1
	avail := maxWidth - extra
	widths := make([]int, nc)
	for ci := range t.Columns {
		col := t.Columns[ci]
		if col.Width > 0 {
			w := col.Width + 2 // rich padding
			if w > avail {
				w = avail
			}
			if w < 1 {
				w = 1
			}
			widths[ci] = w
			continue
		}
		mx := 0
		for _, c := range cells[ci] {
			_, cmax := measure(c)
			if cmax+2 > mx {
				mx = cmax + 2
			}
		}
		if col.MaxWidth > 0 && mx > col.MaxWidth+2 {
			mx = col.MaxWidth + 2
		}
		if mx > avail {
			mx = avail
		}
		if mx == 0 {
			mx = 1
		}
		widths[ci] = mx
	}
	if sum(widths) > avail {
		wrapable := make([]bool, nc)
		for i, c := range t.Columns {
			// fixed-width columns are not collapsed
			wrapable[i] = !c.NoWrap && c.Width == 0
		}
		widths = collapseWidths(widths, wrapable, avail)
		if sum(widths) > avail {
			ones := make([]int, nc)
			for i := range ones {
				if t.Columns[i].Width > 0 {
					ones[i] = 0
				} else {
					ones[i] = 1
				}
			}
			widths = ratioReduce(sum(widths)-avail, ones, widths, widths)
		}
		for ci := range widths {
			if t.Columns[ci].Width > 0 {
				continue // keep fixed rich width
			}
			mx := 0
			for _, c := range cells[ci] {
				_, cmax := measure(c)
				if cmax+2 > mx {
					mx = cmax + 2
				}
			}
			if t.Columns[ci].MaxWidth > 0 && mx > t.Columns[ci].MaxWidth+2 {
				mx = t.Columns[ci].MaxWidth + 2
			}
			if mx < widths[ci] {
				widths[ci] = mx
			}
		}
	}
	tableWidth := sum(widths) + extra
	var b strings.Builder
	if t.Title != "" {
		title := withStyle(runOf(Markup(t.Title)), "italic")
		for _, l := range wrapRun(title, tableWidth) {
			b.WriteString(justify(l, tableWidth, "center").render())
			b.WriteString("\n")
		}
	}
	hline := func(l, mid, r, fill string) {
		b.WriteString(l)
		for i, w := range widths {
			if i > 0 {
				b.WriteString(mid)
			}
			b.WriteString(strings.Repeat(fill, w))
		}
		b.WriteString(r + "\n")
	}
	rowOut := func(idx int, sep string) {
		lines := make([][]styledRun, nc)
		h := 0
		for ci := range t.Columns {
			ov := t.Columns[ci].Overflow
			if ov == "" {
				ov = "ellipsis"
			}
			lines[ci] = wrapRunOverflow(cells[ci][idx], widths[ci]-2, ov)
			if len(lines[ci]) > h {
				h = len(lines[ci])
			}
		}
		for li := 0; li < h; li++ {
			b.WriteString(sep)
			for ci, c := range t.Columns {
				if ci > 0 {
					b.WriteString(sep)
				}
				var l styledRun
				if li < len(lines[ci]) {
					l = lines[ci][li]
				}
				j := c.Justify
				b.WriteString(" " + justify(l, widths[ci]-2, j).render() + " ")
			}
			b.WriteString(sep + "\n")
		}
	}
	hline("┏", "┳", "┓", "━")
	rowOut(0, "┃")
	hline("┡", "╇", "┩", "━")
	for i := range t.Rows {
		rowOut(i+1, "│")
	}
	hline("└", "┴", "┘", "─")
	return b.String()
}
