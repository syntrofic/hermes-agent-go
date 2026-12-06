package skills

import (
	"fmt"
	"sort"
	"strings"
)

// Port of CPython difflib.SequenceMatcher (isjunk=None, autojunk=True) over hashable lines, plus
// unified_diff. Used by `hermes skills diff`.

type seqMatch struct{ a, b, size int }

type opcode struct {
	tag            string
	i1, i2, j1, j2 int
}

type lineMatcher struct {
	a, b []string
	b2j  map[string][]int
}

func newLineMatcher(a, b []string) *lineMatcher {
	m := &lineMatcher{a: a, b: b, b2j: map[string][]int{}}
	for i, e := range b {
		m.b2j[e] = append(m.b2j[e], i)
	}
	if n := len(b); n >= 200 {
		ntest := n/100 + 1
		for e, idx := range m.b2j {
			if len(idx) > ntest {
				delete(m.b2j, e)
			}
		}
	}
	return m
}

func (m *lineMatcher) longest(alo, ahi, blo, bhi int) seqMatch {
	besti, bestj, bestsize := alo, blo, 0
	j2len := map[int]int{}
	for i := alo; i < ahi; i++ {
		newj2len := map[int]int{}
		for _, j := range m.b2j[m.a[i]] {
			if j < blo {
				continue
			}
			if j >= bhi {
				break
			}
			k := j2len[j-1] + 1
			newj2len[j] = k
			if k > bestsize {
				besti, bestj, bestsize = i-k+1, j-k+1, k
			}
		}
		j2len = newj2len
	}
	for besti > alo && bestj > blo && m.a[besti-1] == m.b[bestj-1] {
		besti, bestj, bestsize = besti-1, bestj-1, bestsize+1
	}
	for besti+bestsize < ahi && bestj+bestsize < bhi && m.a[besti+bestsize] == m.b[bestj+bestsize] {
		bestsize++
	}
	return seqMatch{besti, bestj, bestsize}
}

func (m *lineMatcher) matchingBlocks() []seqMatch {
	la, lb := len(m.a), len(m.b)
	queue := [][4]int{{0, la, 0, lb}}
	var blocks []seqMatch
	for len(queue) > 0 {
		q := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		alo, ahi, blo, bhi := q[0], q[1], q[2], q[3]
		x := m.longest(alo, ahi, blo, bhi)
		i, j, k := x.a, x.b, x.size
		if k > 0 {
			blocks = append(blocks, x)
			if alo < i && blo < j {
				queue = append(queue, [4]int{alo, i, blo, j})
			}
			if i+k < ahi && j+k < bhi {
				queue = append(queue, [4]int{i + k, ahi, j + k, bhi})
			}
		}
	}
	sort.Slice(blocks, func(x, y int) bool {
		if blocks[x].a != blocks[y].a {
			return blocks[x].a < blocks[y].a
		}
		if blocks[x].b != blocks[y].b {
			return blocks[x].b < blocks[y].b
		}
		return blocks[x].size < blocks[y].size
	})
	i1, j1, k1 := 0, 0, 0
	var out []seqMatch
	for _, bl := range blocks {
		if i1+k1 == bl.a && j1+k1 == bl.b {
			k1 += bl.size
		} else {
			if k1 > 0 {
				out = append(out, seqMatch{i1, j1, k1})
			}
			i1, j1, k1 = bl.a, bl.b, bl.size
		}
	}
	if k1 > 0 {
		out = append(out, seqMatch{i1, j1, k1})
	}
	return append(out, seqMatch{la, lb, 0})
}

func (m *lineMatcher) opcodes() []opcode {
	i, j := 0, 0
	var out []opcode
	for _, bl := range m.matchingBlocks() {
		tag := ""
		switch {
		case i < bl.a && j < bl.b:
			tag = "replace"
		case i < bl.a:
			tag = "delete"
		case j < bl.b:
			tag = "insert"
		}
		if tag != "" {
			out = append(out, opcode{tag, i, bl.a, j, bl.b})
		}
		i, j = bl.a+bl.size, bl.b+bl.size
		if bl.size > 0 {
			out = append(out, opcode{"equal", bl.a, i, bl.b, j})
		}
	}
	return out
}

func (m *lineMatcher) groupedOpcodes(n int) [][]opcode {
	codes := m.opcodes()
	if len(codes) == 0 {
		codes = []opcode{{"equal", 0, 1, 0, 1}}
	}
	if codes[0].tag == "equal" {
		c := codes[0]
		codes[0] = opcode{c.tag, max(c.i1, c.i2-n), c.i2, max(c.j1, c.j2-n), c.j2}
	}
	if last := codes[len(codes)-1]; last.tag == "equal" {
		codes[len(codes)-1] = opcode{last.tag, last.i1, min(last.i2, last.i1+n), last.j1, min(last.j2, last.j1+n)}
	}
	nn := n + n
	var groups [][]opcode
	var group []opcode
	for _, c := range codes {
		i1, j1 := c.i1, c.j1
		if c.tag == "equal" && c.i2-c.i1 > nn {
			group = append(group, opcode{c.tag, c.i1, min(c.i2, c.i1+n), c.j1, min(c.j2, c.j1+n)})
			groups = append(groups, group)
			group = nil
			i1, j1 = max(c.i1, c.i2-n), max(c.j1, c.j2-n)
		}
		group = append(group, opcode{c.tag, i1, c.i2, j1, c.j2})
	}
	if len(group) > 0 && !(len(group) == 1 && group[0].tag == "equal") {
		groups = append(groups, group)
	}
	return groups
}

func formatRangeUnified(start, stop int) string {
	beginning, length := start+1, stop-start
	if length == 1 {
		return fmt.Sprint(beginning)
	}
	if length == 0 {
		beginning--
	}
	return fmt.Sprintf("%d,%d", beginning, length)
}

// UnifiedDiff is "".join(difflib.unified_diff(a, b, fromfile, tofile)) over keepends lines.
func UnifiedDiff(a, b []string, fromfile, tofile string) string {
	var out strings.Builder
	started := false
	for _, g := range newLineMatcher(a, b).groupedOpcodes(3) {
		if !started {
			started = true
			out.WriteString("--- " + fromfile + "\n")
			out.WriteString("+++ " + tofile + "\n")
		}
		first, last := g[0], g[len(g)-1]
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", formatRangeUnified(first.i1, last.i2), formatRangeUnified(first.j1, last.j2))
		for _, c := range g {
			if c.tag == "equal" {
				for _, l := range a[c.i1:c.i2] {
					out.WriteString(" " + l)
				}
				continue
			}
			if c.tag == "replace" || c.tag == "delete" {
				for _, l := range a[c.i1:c.i2] {
					out.WriteString("-" + l)
				}
			}
			if c.tag == "replace" || c.tag == "insert" {
				for _, l := range b[c.j1:c.j2] {
					out.WriteString("+" + l)
				}
			}
		}
	}
	return out.String()
}

func isPyLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// PySplitlines is str.splitlines(keepends).
func PySplitlines(s string, keepends bool) []string {
	var out []string
	rs := []rune(s)
	start := 0
	for i := 0; i < len(rs); i++ {
		if !isPyLineBreak(rs[i]) {
			continue
		}
		end := i + 1
		if rs[i] == '\r' && i+1 < len(rs) && rs[i+1] == '\n' {
			end = i + 2
		}
		if keepends {
			out = append(out, string(rs[start:end]))
		} else {
			out = append(out, string(rs[start:i]))
		}
		start = end
		i = end - 1
	}
	if start < len(rs) {
		out = append(out, string(rs[start:]))
	}
	return out
}
