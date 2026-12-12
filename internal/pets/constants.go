// Package pets ports official Hermes v0.23.6 petdex pets: agent/pet (constants, render, store,
// manifest) and the parts of agent/terminal_image the pet renderer uses.
package pets

import "math"

const (
	FrameW         = 192
	FrameH         = 208
	FramesPerState = 6
	LoopMS         = 1100

	DefaultScale = 0.33
	MinScale     = 0.1
	MaxScale     = 3.0

	baseUnicodeCols = FrameW / 8
	unicodeMinCols  = 16
)

// ClampScale is clamp_scale: max(MIN_SCALE, min(MAX_SCALE, scale)) with Python's NaN behaviour
// (min(3.0, nan) is 3.0 because nan < 3.0 is false).
func ClampScale(scale float64) float64 {
	v := scale
	if !(v < MaxScale) {
		v = MaxScale
	}
	if !(v > MinScale) {
		v = MinScale
	}
	return v
}

// pyRound is Python 3 round(x) (half to even) for finite x.
func pyRound(x float64) int { return int(math.RoundToEven(x)) }

// ColsForScale is cols_for_scale.
func ColsForScale(scale float64) int {
	if scale == 0 {
		scale = DefaultScale
	}
	c := pyRound(baseUnicodeCols * scale)
	if c < unicodeMinCols {
		return unicodeMinCols
	}
	return c
}

// ResolveCols is resolve_cols.
func ResolveCols(scale float64, unicodeCols int) int {
	if unicodeCols > 0 {
		return unicodeCols
	}
	return ColsForScale(scale)
}

// PetStates are the PetState enum values in declaration order.
var PetStates = []string{"idle", "wave", "run", "failed", "review", "jump", "waiting"}

var (
	legacyStateRows = []string{"idle", "wave", "run", "failed", "review", "jump", "extra1", "extra2"}
	codexStateRows  = []string{"idle", "running-right", "running-left", "waving", "jumping", "failed", "waiting", "running", "review"}
	codexNames      = map[string]string{"wave": "waving", "jump": "jumping", "run": "running"}
)

func stateAliases(state string) []string {
	switch state {
	case "idle", "failed", "review", "waiting":
		return []string{state}
	case "wave", "jump", "run":
		return []string{state, codexNames[state]}
	}
	return []string{state}
}

func stateRowsForGrid(rows int) []string {
	if rows >= len(codexStateRows) {
		return codexStateRows
	}
	return legacyStateRows
}

// StateRowIndex is state_row_index (0 = idle row when nothing matches).
func StateRowIndex(state string, rowCount int) int {
	rows := stateRowsForGrid(rowCount)
	for _, name := range stateAliases(state) {
		for i, r := range rows {
			if r == name {
				return i
			}
		}
	}
	return 0
}
