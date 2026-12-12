package skills

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func scanGuardFile(root *os.Root, rel string) []Finding {
	ext := strings.ToLower(filepath.Ext(rel))
	paddedOnly := !scannableExt[ext] && filepath.Base(rel) != "SKILL.md"
	if paddedOnly && paddedExempt[ext] {
		return nil
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return []Finding{guardFailure(rel, 0, "cannot open skill file")}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return []Finding{guardFailure(rel, 0, "invalid skill file")}
	}
	if paddedOnly && st.Size() > 2_000_000 {
		return nil
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return []Finding{guardFailure(rel, 0, "cannot read skill file")}
	}
	if paddedOnly {
		if bytes.IndexByte(raw[:min(8192, len(raw))], 0) >= 0 {
			return nil
		}
		return skillPadding(strings.Split(strings.TrimPrefix(string(raw), "\ufeff"), "\n"), rel)
	}
	views, findings := decodedSkillViews(raw, rel, ext)
	merged := scanText(views[0], rel, ext)
	if len(views) == 1 {
		return append(findings, merged...)
	}
	// More than one rule can share an ID. Keep primary hits, then add
	// newly revealed lines or raise an existing finding's severity.
	type key struct {
		id   string
		line int
	}
	first := make(map[key]int)
	for i, f := range merged {
		k := key{f.PatternID, f.Line}
		if _, ok := first[k]; !ok {
			first[k] = i
		}
	}
	for _, text := range views[1:] {
		for _, f := range scanText(text, rel, ext) {
			k := key{f.PatternID, f.Line}
			if i, ok := first[k]; !ok {
				first[k] = len(merged)
				merged = append(merged, f)
			} else if severityOrder[f.Severity] < severityOrder[merged[i].Severity] {
				merged[i] = f
			}
		}
	}
	return append(findings, merged...)
}

// Report escaping links without opening their targets. The scanner reads via
// os.Root even after the structural pass, so changing a link between the two
// passes cannot cause the auditor to print data from outside the bundle.
func inspectSkillFiles(path string) []Finding {
	st, err := os.Lstat(path)
	if err != nil {
		return []Finding{guardFailure(filepath.Base(path), 0, "cannot inspect skill")}
	}
	if !st.IsDir() {
		root, err := os.OpenRoot(filepath.Dir(path))
		if err != nil {
			return []Finding{guardFailure(filepath.Base(path), 0, "cannot open parent")}
		}
		defer root.Close()
		return scanGuardFile(root, filepath.Base(path))
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return []Finding{guardFailure(filepath.Base(path), 0, "cannot open skill directory")}
	}
	defer root.Close()
	realDir, err := filepath.EvalSymlinks(path)
	if err != nil {
		return []Finding{guardFailure(filepath.Base(path), 0, "cannot resolve skill directory")}
	}
	realDir, err = filepath.Abs(realDir)
	if err != nil {
		return []Finding{guardFailure(filepath.Base(path), 0, "cannot resolve skill directory")}
	}
	var files []string
	var total int64
	var count int
	var out []Finding
	add := func(id, severity, category, rel, match, desc string) {
		out = append(out, Finding{id, severity, category, rel, 0, match, desc})
	}
	err = fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		count++
		if d.Type()&os.ModeSymlink != 0 {
			link := filepath.Join(realDir, rel)
			dest, err := filepath.EvalSymlinks(link)
			if os.IsNotExist(err) {
				target, e := root.Readlink(rel)
				if e == nil {
					if !filepath.IsAbs(target) {
						target = filepath.Join(filepath.Dir(link), target)
					}
					dest, err = filepath.Clean(target), nil
				}
			}
			if err != nil {
				add("broken_symlink", "medium", "traversal", rel, "broken symlink", "broken or circular symlink")
				return nil
			}
			local, e := filepath.Rel(realDir, dest)
			if e != nil || !filepath.IsLocal(local) {
				add("symlink_escape", "critical", "traversal", rel, "symlink -> "+dest, "symlink points outside the skill directory")
				return nil
			}
			if resolved, e := root.Stat(rel); e == nil && resolved.Mode().IsRegular() {
				files = append(files, rel)
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			out = append(out, guardFailure(rel, 0, "invalid skill file"))
			return nil
		}
		files = append(files, rel)
		size := info.Size()
		total += size
		if size > 256*1024 {
			add("oversized_file", "medium", "structural", rel, fmt.Sprintf("%dKB", size/1024), fmt.Sprintf("file is %dKB (limit: 256KB)", size/1024))
		}
		ext := strings.ToLower(filepath.Ext(rel))
		if suspiciousBinary[ext] {
			add("binary_file", "critical", "structural", rel, "binary: "+ext, "binary/executable file ("+ext+") should not be in a skill")
		}
		if !scriptExt[ext] && info.Mode().Perm()&0111 != 0 {
			add("unexpected_executable", "medium", "structural", rel, "executable bit set", "file has executable permission but is not a recognized script type")
		}
		return nil
	})
	if err != nil {
		out = append(out, guardFailure("(directory)", 0, "skill inspection interrupted"))
	}
	if count > 50 {
		add("too_many_files", "medium", "structural", "(directory)", fmt.Sprintf("%d files", count), fmt.Sprintf("skill has %d files (limit: 50)", count))
	}
	if total > 5120*1024 {
		add("oversized_skill", "low", "structural", "(directory)", fmt.Sprintf("%dKB total", total/1024), fmt.Sprintf("skill is %dKB total (limit: 5120KB)", total/1024))
	}
	for _, rel := range files {
		out = append(out, scanGuardFile(root, rel)...)
	}
	return out
}
