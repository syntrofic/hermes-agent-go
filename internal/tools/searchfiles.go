package tools

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	defaultSearchLimit  = 50
	defaultSearchOffset = 0
	maxSearchScan       = 2000
	densifyMinMatches   = 5
)

const matchesFormat = "path-grouped: each file path on its own line, followed by " +
	"indented '<line>: <content>' rows for matches in that file"

// SearchFiles is official search typography, denylist, redaction, and repeat-search guard.
func SearchFiles(args map[string]any, env Env) string {
	pattern := argString(args, "pattern", "")
	if strings.TrimSpace(pattern) == "" {
		return officialJSON(map[string]any{"error": "pattern is required"})
	}
	target := argString(args, "target", "content")
	if target == "" {
		target = "content"
	}
	rawPath := argString(args, "path", ".")
	if isNTNamespacePath(rawPath) {
		return officialJSON(map[string]any{"error": ntNamespaceError(rawPath, "Search")})
	}
	root := expandPath(rawPath, env.Cwd, env.Home)
	resolved := resolveExistingOrJoin(root)
	if err := getReadBlockError(rawPath, resolved, env); err != "" {
		return officialJSON(map[string]any{"error": err})
	}
	limit := argInt(args, "limit", defaultSearchLimit)
	offset := argInt(args, "offset", defaultSearchOffset)
	if limit < 1 {
		limit = 1
	}
	if offset < 0 {
		offset = 0
	}
	fileGlob := argString(args, "file_glob", "")
	outputMode := argString(args, "output_mode", "content")
	if outputMode == "" {
		outputMode = "content"
	}
	contextN := argInt(args, "context", 0)
	order := argString(args, "order", "discovery")
	searchKey := fmt.Sprintf("search\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d\x00%s", pattern, target, rawPath, fileGlob, limit, offset, order)
	count := env.state().bumpSearch(searchKey)
	if count >= 4 {
		return officialJSON(map[string]any{
			"error":            fmt.Sprintf("BLOCKED: You have run this exact search %d times in a row. The results have NOT changed. You already have this information. STOP re-searching and proceed with your task.", count),
			"pattern":          pattern,
			"already_searched": count,
		})
	}
	st, err := os.Stat(root)
	if err != nil {
		return officialJSON(map[string]any{"error": "Path not found: " + rawPath})
	}
	var result map[string]any
	omitted := 0
	if target == "files" {
		result, omitted = searchFileNames(root, st, pattern, offset, limit, env)
	} else {
		result, omitted = searchContent(root, st, pattern, fileGlob, outputMode, contextN, offset, limit, env)
	}
	if omitted > 0 {
		result["_omitted"] = fmt.Sprintf("%d result(s) omitted because they target credential, token, cache, or secret-bearing environment files.", omitted)
	}
	if result["truncated"] == true {
		result["_hint"] = fmt.Sprintf("Results truncated. Use offset=%d to see more, or narrow with a more specific pattern or file_glob.", offset+limit)
	}
	if count >= 3 {
		result["_warning"] = fmt.Sprintf("You have run this exact search %d times consecutively. The results have not changed. Use the information you already have.", count)
	}
	return officialJSON(result)
}

func searchFileNames(root string, st os.FileInfo, pattern string, offset, limit int, env Env) (map[string]any, int) {
	var names []string
	omitted := 0
	scan := 0
	_ = walkReadable(root, st, func(path string, d os.DirEntry) {
		if scan >= maxSearchScan {
			return
		}
		if d.IsDir() {
			return
		}
		if getReadBlockError(path, path, env) != "" {
			omitted++
			return
		}
		scan++
		base := d.Name()
		ok, err := filepath.Match(pattern, base)
		if err != nil || !ok {
			rel, _ := filepath.Rel(root, path)
			ok, _ = filepath.Match(pattern, rel)
			if !ok {
				ok = strings.Contains(strings.ToLower(base), strings.ToLower(strings.Trim(pattern, "*")))
			}
		}
		if ok {
			names = append(names, path)
		}
	})
	total := len(names)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := names[offset:end]
	out := map[string]any{"total_count": total, "files": page}
	if end < total {
		out["truncated"] = true
		out["total_count_is_lower_bound"] = true
	}
	return out, omitted
}

func searchContent(root string, st os.FileInfo, pattern, fileGlob, mode string, contextN, offset, limit int, env Env) (map[string]any, int) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return map[string]any{"error": "Invalid regex pattern: " + err.Error()}, 0
	}
	var hits []hit
	counts := map[string]int{}
	omitted := 0
	scan := 0
	_ = walkReadable(root, st, func(path string, d os.DirEntry) {
		if d.IsDir() {
			return
		}
		if getReadBlockError(path, path, env) != "" {
			omitted++
			return
		}
		if fileGlob != "" {
			ok, err := filepath.Match(fileGlob, d.Name())
			if err != nil || !ok {
				return
			}
		}
		scan++
		if scan > maxSearchScan {
			return
		}
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		sample := make([]byte, 800)
		n, _ := io.ReadFull(f, sample)
		if isBinary(sample[:n]) {
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return
		}
		raw, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err != nil {
			return
		}
		lines := splitLines(string(raw))
		secret := isSecretFileArg(path)
		for i, line := range lines {
			if !re.MatchString(line) {
				continue
			}
			counts[path]++
			if mode == "count" {
				continue
			}
			if mode == "files_only" {
				if counts[path] == 1 {
					hits = append(hits, hit{Path: path})
				}
				continue
			}
			text := line
			if contextN > 0 {
				lo := i - contextN
				if lo < 0 {
					lo = 0
				}
				hi := i + contextN + 1
				if hi > len(lines) {
					hi = len(lines)
				}
				text = strings.Join(lines[lo:hi], "\n")
			}
			text = redactSensitiveText(text, secret)
			hits = append(hits, hit{Path: path, Line: i + 1, Content: text})
		}
	})
	out := map[string]any{"total_count": 0}
	if mode == "count" {
		out["counts"] = counts
		n := 0
		for _, c := range counts {
			n += c
		}
		out["total_count"] = n
		return out, omitted
	}
	total := len(hits)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := hits[offset:end]
	out["total_count"] = total
	if mode == "files_only" {
		var files []string
		for _, h := range page {
			files = append(files, h.Path)
		}
		out["files"] = files
	} else if len(page) >= densifyMinMatches {
		out["matches_format"] = matchesFormat
		out["matches_text"] = densify(page)
	} else if len(page) > 0 {
		var arr []map[string]any
		for _, h := range page {
			arr = append(arr, map[string]any{"path": h.Path, "line": h.Line, "content": h.Content})
		}
		out["matches"] = arr
	}
	if end < total || scan > maxSearchScan && total >= limit {
		out["truncated"] = true
		out["total_count_is_lower_bound"] = true
	}
	return out, omitted
}

type hit struct {
	Path, Content string
	Line          int
}

func densify(hits []hit) string {
	var b strings.Builder
	cur := ""
	for _, m := range hits {
		if m.Path != cur {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(m.Path)
			cur = m.Path
		}
		b.WriteString(fmt.Sprintf("\n  %d: %s", m.Line, strings.TrimRight(m.Content, " \t\r\n")))
	}
	return b.String()
}

func walkReadable(root string, st os.FileInfo, fn func(string, os.DirEntry)) error {
	if !st.IsDir() {
		fn(root, fileEntry{name: filepath.Base(root), dir: false, info: st})
		return nil
	}
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == ".git" || base == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		fn(path, d)
		return nil
	})
}

type fileEntry struct {
	name string
	dir  bool
	info os.FileInfo
}

func (f fileEntry) Name() string               { return f.name }
func (f fileEntry) IsDir() bool                { return f.dir }
func (f fileEntry) Type() os.FileMode          { return f.info.Mode().Type() }
func (f fileEntry) Info() (os.FileInfo, error) { return f.info, nil }

var _ fs.DirEntry = fileEntry{}
