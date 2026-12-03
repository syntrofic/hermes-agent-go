package tools

// seqMatcher is a faithful subset of Python difflib.SequenceMatcher
// (autojunk=True, isjunk=None), used by official fuzzy strategies.
type seqMatcher struct {
	a, b       []rune
	b2j        map[rune][]int
	bjunk      map[rune]struct{}
	matching   [][3]int
	haveBlocks bool
}

func newSeqMatcher(a, b []rune) *seqMatcher {
	m := &seqMatcher{a: a, b: b, b2j: map[rune][]int{}}
	for i, ch := range b {
		m.b2j[ch] = append(m.b2j[ch], i)
	}
	m.autoJunk()
	return m
}

func newSeqMatcherStr(a, b string) *seqMatcher {
	return newSeqMatcher([]rune(a), []rune(b))
}

func (m *seqMatcher) autoJunk() {
	// CPython: isjunk=None leaves bjunk empty; autojunk only evicts "popular"
	// elements from b2j (they can still extend an existing match).
	n := len(m.b)
	if n < 200 {
		return
	}
	ntest := n/100 + 1
	for ch, idxs := range m.b2j {
		if len(idxs) > ntest {
			delete(m.b2j, ch)
		}
	}
}

func (m *seqMatcher) isBJunk(ch rune) bool {
	return false
}

func (m *seqMatcher) findLongestMatch(alo, ahi, blo, bhi int) (besti, bestj, bestsize int) {
	besti, bestj, bestsize = alo, blo, 0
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
	for besti > alo && bestj > blo && !m.isBJunk(m.b[bestj-1]) && m.a[besti-1] == m.b[bestj-1] {
		besti--
		bestj--
		bestsize++
	}
	for besti+bestsize < ahi && bestj+bestsize < bhi && !m.isBJunk(m.b[bestj+bestsize]) && m.a[besti+bestsize] == m.b[bestj+bestsize] {
		bestsize++
	}
	for besti > alo && bestj > blo && m.isBJunk(m.b[bestj-1]) && m.a[besti-1] == m.b[bestj-1] {
		besti--
		bestj--
		bestsize++
	}
	for besti+bestsize < ahi && bestj+bestsize < bhi && m.isBJunk(m.b[bestj+bestsize]) && m.a[besti+bestsize] == m.b[bestj+bestsize] {
		bestsize++
	}
	return besti, bestj, bestsize
}

func (m *seqMatcher) matchingBlocks() [][3]int {
	if m.haveBlocks {
		return m.matching
	}
	type q struct{ alo, ahi, blo, bhi int }
	queue := []q{{0, len(m.a), 0, len(m.b)}}
	var matching [][3]int
	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		i, j, k := m.findLongestMatch(cur.alo, cur.ahi, cur.blo, cur.bhi)
		if k > 0 {
			matching = append(matching, [3]int{i, j, k})
			if cur.alo < i && cur.blo < j {
				queue = append(queue, q{cur.alo, i, cur.blo, j})
			}
			if i+k < cur.ahi && j+k < cur.bhi {
				queue = append(queue, q{i + k, cur.ahi, j + k, cur.bhi})
			}
		}
	}
	// sort by a index
	for i := 0; i < len(matching); i++ {
		for j := i + 1; j < len(matching); j++ {
			if matching[j][0] < matching[i][0] {
				matching[i], matching[j] = matching[j], matching[i]
			}
		}
	}
	var collapsed [][3]int
	var i1, j1, k1 int
	for _, blk := range matching {
		i2, j2, k2 := blk[0], blk[1], blk[2]
		if i1+k1 == i2 && j1+k1 == j2 {
			k1 += k2
			continue
		}
		if k1 > 0 {
			collapsed = append(collapsed, [3]int{i1, j1, k1})
		}
		i1, j1, k1 = i2, j2, k2
	}
	if k1 > 0 {
		collapsed = append(collapsed, [3]int{i1, j1, k1})
	}
	collapsed = append(collapsed, [3]int{len(m.a), len(m.b), 0})
	m.matching = collapsed
	m.haveBlocks = true
	return m.matching
}

func (m *seqMatcher) ratio() float64 {
	matches := 0
	for _, blk := range m.matchingBlocks() {
		matches += blk[2]
	}
	total := len(m.a) + len(m.b)
	if total == 0 {
		return 1
	}
	return 2.0 * float64(matches) / float64(total)
}

type opcode struct {
	tag            string
	i1, i2, j1, j2 int
}

func (m *seqMatcher) opcodes() []opcode {
	var ops []opcode
	i, j := 0, 0
	for _, blk := range m.matchingBlocks() {
		ai, bj, size := blk[0], blk[1], blk[2]
		var tag string
		if i < ai && j < bj {
			tag = "replace"
		} else if i < ai {
			tag = "delete"
		} else if j < bj {
			tag = "insert"
		}
		if tag != "" {
			ops = append(ops, opcode{tag, i, ai, j, bj})
		}
		if size > 0 {
			ops = append(ops, opcode{"equal", ai, ai + size, bj, bj + size})
		}
		i, j = ai+size, bj+size
	}
	return ops
}

func difflibRatio(a, b string) float64 {
	if a == b {
		return 1
	}
	return newSeqMatcherStr(a, b).ratio()
}
