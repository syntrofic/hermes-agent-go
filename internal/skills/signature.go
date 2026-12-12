package skills

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"runtime"
)

// CatalogSignature mirrors tools.skills_tool._skills_scan_signature. A
// directory mtime alone loses installs on coarse filesystems. Include the
// immediate child directories at each level, even at the depth limit.
func CatalogSignature(opts ScanOpts) [32]byte {
	opts = LoadOptsFromConfig(opts)
	h := sha256.New()
	platform := opts.Platform
	if platform == "" {
		platform = runtime.GOOS
	}
	fmt.Fprintf(h, "%s\x00", platform)
	for _, name := range DisabledNames(opts) {
		fmt.Fprintf(h, "disabled:%s\x00", name)
	}
	for _, root := range SearchRoots(opts) {
		directorySignature(h, root.Dir, 6)
	}
	var sig [32]byte
	copy(sig[:], h.Sum(nil))
	return sig
}

func directorySignature(h hash.Hash, dir string, depth int) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	fmt.Fprintf(h, "root:%s\x00%d\x00", dir, info.ModTime().UnixNano())
	isSkill := false
	var names []string
	for _, d := range entries {
		if d.IsDir() {
			names = append(names, d.Name())
			fmt.Fprintf(h, "%s\x00", d.Name())
		} else if d.Name() == "SKILL.md" {
			isSkill = true
		}
	}
	if depth <= 0 {
		return
	}
	for _, name := range names {
		if excludedSkillDirs[name] || isSkill && skillSupportDirs[name] {
			continue
		}
		// The catalog walk and this signature both avoid following nested
		// symlinks. Trusted project roots are selected by SearchRoots.
		directorySignature(h, filepath.Join(dir, name), depth-1)
	}
}
