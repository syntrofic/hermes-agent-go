package tools

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultReadOffset = 1
	defaultReadLimit  = 2000
	maxReadChars      = 100_000
	maxLineLength     = 2000
	dirListingMax     = 500
)

// ReadFile is a subset of official read_file: text files with LINE_NUM|CONTENT
// pagination, directory listings, binary refusal. Document extractors are deferred.
func ReadFile(args map[string]any, env Env) string {
	rawPath := argString(args, "path", "")
	if strings.TrimSpace(rawPath) == "" {
		return officialJSON(map[string]any{"error": "path is required"})
	}
	offset := argInt(args, "offset", defaultReadOffset)
	limit := argInt(args, "limit", defaultReadLimit)
	if limit < 1 {
		limit = 1
	}
	if limit > defaultReadLimit {
		limit = defaultReadLimit
	}

	path := expandPath(rawPath, env.Cwd, env.Home)
	st, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return officialJSON(map[string]any{"error": "File not found: " + rawPath})
		}
		return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
	}
	if st.Mode()&os.ModeSymlink != 0 {
		// Resolve for regular-file reads; listing a symlink-to-dir follows the target.
		target, e := filepath.EvalSymlinks(path)
		if e != nil {
			return officialJSON(map[string]any{"error": fmt.Sprintf("Not a regular file: %s", rawPath)})
		}
		path = target
		st, err = os.Stat(path)
		if err != nil {
			return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
		}
	}
	if st.IsDir() {
		return listDirectory(path)
	}
	if !st.Mode().IsRegular() {
		return officialJSON(map[string]any{"error": fmt.Sprintf("Not a regular file: %s", rawPath)})
	}
	return readTextFile(path, offset, limit, st.Size(), env)
}

func readTextFile(path string, offset, limit int, fileSize int64, env Env) string {
	if fileSize == 0 {
		recordFullRead(path, env, 0)
		return officialJSON(map[string]any{
			"content": "", "total_lines": 0, "file_size": 0,
			"hint": "File is empty (0 bytes).",
		})
	}
	f, err := os.Open(path)
	if err != nil {
		return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
	}
	defer f.Close()
	sample := make([]byte, 1000)
	n, _ := io.ReadFull(f, sample)
	sample = sample[:n]
	if isBinary(sample) {
		return officialJSON(map[string]any{
			"error":     "Cannot read binary file; use vision_analyze for images.",
			"is_binary": true,
			"file_size": fileSize,
		})
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
	}
	raw, err := io.ReadAll(io.LimitReader(f, 8*1024*1024))
	if err != nil {
		return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
	}
	text := string(raw)
	if strings.HasPrefix(text, "\ufeff") {
		text = strings.TrimPrefix(text, "\ufeff")
	}
	endsNL := strings.HasSuffix(text, "\n")
	lines := splitLines(text)
	total := len(lines)
	start := offset
	if offset < 0 {
		// Official: negative offset means last N lines.
		n := -offset
		if n > limit {
			n = limit
		}
		start = total - n + 1
		if start < 1 {
			start = 1
		}
	}
	if start < 1 {
		start = 1
	}
	if start > total && total > 0 {
		return officialJSON(map[string]any{
			"content":     "",
			"total_lines": total,
			"file_size":   fileSize,
			"hint":        fmt.Sprintf("Note: offset %d is beyond the end of the file (%d lines total). Retry with offset <= %d.", start, total, total),
		})
	}
	end := start + limit - 1
	if end > total {
		end = total
	}
	page := lines[start-1 : end]
	// Char budget on formatted content: trim last complete line.
	content, next := formatNumbered(page, start, maxReadChars)
	out := map[string]any{
		"content":     content,
		"total_lines": total,
		"file_size":   fileSize,
	}
	truncated := end < total || next > 0
	if truncated {
		out["truncated"] = true
		if next == 0 {
			next = end + 1
		}
		out["next_offset"] = next
		out["hint"] = fmt.Sprintf("Use offset=%d to continue reading (showing %d-%d of %d lines)", next, start, next-1, total)
	}
	if !truncated && !endsNL {
		// already handled by splitLines (no phantom last line)
	}
	_ = endsNL
	if !truncated && start == 1 && end == total {
		recordFullRead(path, env, fileSize)
	}
	return officialJSON(out)
}

func recordFullRead(path string, env Env, fileSize int64) {
	sum := ""
	var mtime int64
	if st, err := os.Stat(path); err == nil {
		mtime = st.ModTime().UnixNano()
	}
	if b, err := os.ReadFile(path); err == nil {
		sum = sha256Hex(b)
		fileSize = int64(len(b))
	}
	env.state().recordFull(resolveExistingOrJoin(path), fileSize, mtime, sum)
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.TrimSuffix(text, "\n")
	return strings.Split(text, "\n")
}

func formatNumbered(lines []string, start, maxChars int) (string, int) {
	var b strings.Builder
	lastOK := start
	for i, line := range lines {
		n := start + i
		body := line
		if len(body) > maxLineLength {
			body = body[:maxLineLength] + "... [truncated]"
		}
		row := fmt.Sprintf("%d|%s", n, body)
		add := row
		if b.Len() > 0 {
			add = "\n" + row
		}
		if maxChars > 0 && b.Len()+len(add) > maxChars && b.Len() > 0 {
			return b.String(), lastOK + 1
		}
		b.WriteString(add)
		lastOK = n
	}
	return b.String(), 0
}

func isBinary(sample []byte) bool {
	if !utf8.Valid(sample) && containsNUL(sample) {
		return true
	}
	return containsNUL(sample)
}

func containsNUL(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return true
		}
	}
	return false
}

func listDirectory(path string) string {
	entries, err := os.ReadDir(path)
	if err != nil {
		return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
	}
	type item struct {
		name, typ, target, mtime string
		size                     int64
	}
	var items []item
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		it := item{name: e.Name(), typ: "file", size: info.Size(), mtime: info.ModTime().UTC().Format("2006-01-02 15:04")}
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			it.typ = "link"
			if t, err := os.Readlink(filepath.Join(path, e.Name())); err == nil {
				it.target = t
			}
		case info.IsDir():
			it.typ = "dir"
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool {
		if (items[i].typ == "dir") != (items[j].typ == "dir") {
			return items[i].typ == "dir"
		}
		return items[i].name < items[j].name
	})
	dirs := 0
	for _, it := range items {
		if it.typ == "dir" {
			dirs++
		}
	}
	shown := items
	if len(shown) > dirListingMax {
		shown = shown[:dirListingMax]
	}
	header := fmt.Sprintf("%s: %d entries (%d dirs, %d other). size  mtime  name", path, len(items), dirs, len(items)-dirs)
	rows := []string{header}
	for _, it := range shown {
		display := it.name
		if it.typ == "dir" {
			display += "/"
		}
		if it.typ == "link" && it.target != "" {
			display += " -> " + it.target
		}
		rows = append(rows, fmt.Sprintf("%10d  %s  %s", it.size, it.mtime, display))
	}
	out := map[string]any{
		"path":          path,
		"is_directory":  true,
		"total_entries": len(items),
		"content":       strings.Join(rows, "\n"),
	}
	if len(items) > len(shown) {
		out["truncated"] = true
		out["hint"] = fmt.Sprintf("Showing %d of %d entries. Use search_files with target='files' and a glob to narrow it.", len(shown), len(items))
	}
	_ = time.Time{}
	return officialJSON(out)
}
