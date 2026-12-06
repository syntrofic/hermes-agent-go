package curator

import (
	"math"
	"strconv"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func iterIndex(base string) []string { return skills.IterSkillIndexFiles(base) }

// pyFixed1 is Python f"{x:.1f}" (round-half-even on the binary value, like Go's 'f').
func pyFixed1(x float64) string {
	if math.IsInf(x, 0) || math.IsNaN(x) {
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return strconv.FormatFloat(x, 'f', 1, 64)
}
