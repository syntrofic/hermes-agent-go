package cli

import "runtime"

// The Darwin recording uses BSD stat/touch, native directory order, and
// Apple Git and awk. Compression of the seeded fixture differs by 0.1 KiB.
// Both platforms compare the complete output from the official Python CLI.
func checkpointPruneGolden() string {
	if runtime.GOOS == "darwin" {
		return "checkpoints_prune_darwin.json"
	}
	return "checkpoints_prune.json"
}
