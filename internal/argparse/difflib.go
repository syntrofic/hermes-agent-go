package argparse

import "sort"

type match struct{ a, b, size int }

func longestMatch(a, b []rune, alo, ahi, blo, bhi int) match {
	besti, bestj, bestsize := alo, blo, 0
	prev := make(map[int]int)
	for i := alo; i < ahi; i++ {
		cur := make(map[int]int)
		for j := blo; j < bhi; j++ {
			if a[i] == b[j] {
				k := prev[j-1] + 1
				cur[j] = k
				if k > bestsize {
					besti, bestj, bestsize = i-k+1, j-k+1, k
				}
			}
		}
		prev = cur
	}
	return match{besti, bestj, bestsize}
}

func matchingBlocksTotal(a, b []rune) int {
	type span struct{ alo, ahi, blo, bhi int }
	queue := []span{{0, len(a), 0, len(b)}}
	total := 0
	for len(queue) > 0 {
		s := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		m := longestMatch(a, b, s.alo, s.ahi, s.blo, s.bhi)
		if m.size > 0 {
			total += m.size
			if s.alo < m.a && s.blo < m.b {
				queue = append(queue, span{s.alo, m.a, s.blo, m.b})
			}
			if m.a+m.size < s.ahi && m.b+m.size < s.bhi {
				queue = append(queue, span{m.a + m.size, s.ahi, m.b + m.size, s.bhi})
			}
		}
	}
	return total
}

// ratio is difflib.SequenceMatcher(None, a, b).ratio().
func ratio(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	t := len(ra) + len(rb)
	if t == 0 {
		return 1.0
	}
	return 2.0 * float64(matchingBlocksTotal(ra, rb)) / float64(t)
}

// getCloseMatches is difflib.get_close_matches(word, possibilities, n, cutoff).
func getCloseMatches(word string, possibilities []string, n int, cutoff float64) []string {
	type sc struct {
		score float64
		s     string
	}
	var res []sc
	for _, x := range possibilities {
		if r := ratio(x, word); r >= cutoff {
			res = append(res, sc{r, x})
		}
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].score != res[j].score {
			return res[i].score > res[j].score
		}
		return res[i].s > res[j].s
	})
	var out []string
	for i := 0; i < len(res) && i < n; i++ {
		out = append(out, res[i].s)
	}
	return out
}

// GetCloseMatches is Python difflib.get_close_matches.
func GetCloseMatches(word string, possibilities []string, n int, cutoff float64) []string {
	return getCloseMatches(word, possibilities, n, cutoff)
}
