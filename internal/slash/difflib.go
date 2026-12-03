package slash

import "sort"

// closeMatches is Python difflib.get_close_matches (n, cutoff) using SequenceMatcher.ratio.
func closeMatches(word string, possible []string, n int, cutoff float64) []string {
	type scored struct {
		s string
		r float64
		i int
	}
	var hits []scored
	for i, p := range possible {
		r := sequenceRatio(word, p)
		if r >= cutoff {
			hits = append(hits, scored{p, r, i})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].r != hits[j].r {
			return hits[i].r > hits[j].r
		}
		return hits[i].i < hits[j].i
	})
	if len(hits) > n {
		hits = hits[:n]
	}
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.s
	}
	return out
}

func sequenceRatio(a, b string) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	matches := matchBlocks([]byte(a), []byte(b))
	return 2 * float64(matches) / float64(len(a)+len(b))
}

// Ratcliff/Obershelp matching-block length (Python difflib.SequenceMatcher without junk).
func matchBlocks(a, b []byte) int {
	type span struct{ alo, ahi, blo, bhi int }
	stack := []span{{0, len(a), 0, len(b)}}
	total := 0
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		i, j, k := longestMatch(a, b, s.alo, s.ahi, s.blo, s.bhi)
		if k == 0 {
			continue
		}
		total += k
		if i > s.alo && j > s.blo {
			stack = append(stack, span{s.alo, i, s.blo, j})
		}
		if i+k < s.ahi && j+k < s.bhi {
			stack = append(stack, span{i + k, s.ahi, j + k, s.bhi})
		}
	}
	return total
}

func longestMatch(a, b []byte, alo, ahi, blo, bhi int) (bestI, bestJ, bestSize int) {
	j2len := map[int]int{}
	for i := alo; i < ahi; i++ {
		newJ2len := map[int]int{}
		for j := blo; j < bhi; j++ {
			if a[i] != b[j] {
				continue
			}
			k := 1
			if prev, ok := j2len[j-1]; ok {
				k = prev + 1
			}
			newJ2len[j] = k
			if k > bestSize {
				bestI, bestJ, bestSize = i-k+1, j-k+1, k
			}
		}
		j2len = newJ2len
	}
	return
}
