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

// ReadFile is official read_file typography, extractors, denylist, redaction, and re-read guards.
func ReadFile(args map[string]any, env Env) string {
	rawPath := argString(args, "path", "")
	if strings.TrimSpace(rawPath) == "" {
		return officialJSON(map[string]any{"error": "path is required"})
	}
	rawOffset := argInt(args, "offset", defaultReadOffset)
	limit := argInt(args, "limit", defaultReadLimit)
	if limit < 1 {
		limit = 1
	}
	if limit > defaultReadLimit {
		limit = defaultReadLimit
	}
	if isNTNamespacePath(rawPath) {
		return officialJSON(map[string]any{"error": ntNamespaceError(rawPath, "Read")})
	}
	expanded := expandPath(rawPath, env.Cwd, env.Home)
	resolved := resolveExistingOrJoin(expanded)
	if err := getReadBlockError(rawPath, resolved, env); err != "" {
		return officialJSON(map[string]any{"error": err})
	}
	if kind := specialFileKind(expanded); kind != "" {
		return officialJSON(map[string]any{
			"success": false,
			"note":    fmt.Sprintf("'%s' is %s, not a regular file — reading it would block indefinitely, so no read was attempted. Use terminal utilities if you need to interact with it.", rawPath, kind),
		})
	}
	st, err := os.Lstat(expanded)
	if err != nil {
		if os.IsNotExist(err) {
			return officialJSON(map[string]any{"error": "File not found: " + rawPath})
		}
		return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
	}
	path := expanded
	if st.Mode()&os.ModeSymlink != 0 {
		target, e := filepath.EvalSymlinks(path)
		if e != nil {
			return officialJSON(map[string]any{"error": fmt.Sprintf("Not a regular file: %s", rawPath)})
		}
		path = target
		resolved = path
		if err := getReadBlockError(rawPath, resolved, env); err != "" {
			return officialJSON(map[string]any{"error": err})
		}
		st, err = os.Stat(path)
		if err != nil {
			return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
		}
	} else {
		resolved = resolveExistingOrJoin(path)
	}
	if st.IsDir() {
		if err := getReadBlockError(rawPath, resolved, env); err != "" {
			return officialJSON(map[string]any{"error": err})
		}
		return listDirectory(path)
	}
	if kind := specialFileKind(path); kind != "" {
		return officialJSON(map[string]any{
			"success": false,
			"note":    fmt.Sprintf("'%s' is %s, not a regular file — reading it would block indefinitely, so no read was attempted. Use terminal utilities if you need to interact with it.", rawPath, kind),
		})
	}
	if !st.Mode().IsRegular() {
		return officialJSON(map[string]any{"error": fmt.Sprintf("Not a regular file: %s", rawPath)})
	}
	if isExtractableDocument(path) {
		return readExtracted(rawPath, path, rawOffset, limit, st.Size(), env)
	}
	ext := strings.ToLower(filepath.Ext(path))
	if binaryExt[ext] || opaqueDocExt[ext] || ext == ".pdf" {
		return officialJSON(map[string]any{
			"error": fmt.Sprintf("Cannot read binary file '%s' (%s). Use vision_analyze for images, or terminal to inspect binary files.", rawPath, ext),
		})
	}
	return readTextFile(rawPath, path, rawOffset, limit, st.Size(), env)
}

func readExtracted(rawPath, path string, offset, limit int, fileSize int64, env Env) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
	}
	text, err := extractDocument(path, data)
	if err != nil {
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".ipynb" {
			return officialJSON(map[string]any{"error": fmt.Sprintf("Cannot read '%s' (%s): document extraction failed — %v. Use terminal utilities to inspect or convert the file.", rawPath, ext, err)})
		}
		return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
	}
	return pageExtracted(rawPath, path, text, offset, limit, fileSize, env)
}

func pageExtracted(rawPath, path, extracted string, offset, limit int, fileSize int64, env Env) string {
	lines := splitLines(extracted)
	total := len(lines)
	start, limit := settleReadWindow(offset, limit, total)
	if start > total && total > 0 {
		return officialJSON(map[string]any{
			"content": "", "total_lines": total, "file_size": fileSize,
			"extracted_document": true,
			"hint":               fmt.Sprintf("Note: offset %d is beyond the end of the file (%d lines total). Retry with offset <= %d.", start, total, total),
		})
	}
	end := start + limit - 1
	if end > total {
		end = total
	}
	page := ""
	if start <= total && total > 0 {
		page = strings.Join(lines[start-1:end], "\n")
	}
	content := ""
	if page != "" {
		content = addLineNumbers(page, start, maxLineLength)
	}
	out := map[string]any{
		"content": content, "total_lines": total, "file_size": fileSize,
		"extracted_document": true,
	}
	truncated := end < total
	if truncated {
		out["truncated"] = true
		out["hint"] = fmt.Sprintf("Use offset=%d to continue reading (showing %d-%d of %d lines)", end+1, start, end, total)
	}
	if metaTrim, meta := applyCharBudget(content, start, total, maxReadChars); meta != nil {
		out["content"] = metaTrim
		for k, v := range meta {
			out[k] = v
		}
		content = metaTrim
		truncated = true
	}
	return finishReadResult(out, rawPath, path, start, limit, fileSize, truncated, content, env)
}

func settleReadWindow(offset, limit, total int) (start, lim int) {
	lim = limit
	if offset < 0 {
		n := -offset
		if n > lim {
			n = lim
		}
		start = total - n + 1
		if start < 1 {
			start = 1
		}
		return start, lim
	}
	if offset < 1 {
		offset = 1
	}
	return offset, lim
}

func readTextFile(rawPath, path string, offset, limit int, fileSize int64, env Env) string {
	if fileSize == 0 {
		out := map[string]any{"content": "", "total_lines": 0, "file_size": 0, "hint": "File is empty (0 bytes)."}
		return finishReadResult(out, rawPath, path, 1, limit, 0, false, "", env)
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
			"error":     describeBinary(sample, fileSize),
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
	lines := splitLines(text)
	total := len(lines)
	start, limit := settleReadWindow(offset, limit, total)
	if start > total && total > 0 {
		return officialJSON(map[string]any{
			"content": "", "total_lines": total, "file_size": fileSize,
			"hint": fmt.Sprintf("Note: offset %d is beyond the end of the file (%d lines total). Retry with offset <= %d.", start, total, total),
		})
	}
	end := start + limit - 1
	if end > total {
		end = total
	}
	page := strings.Join(lines[start-1:end], "\n")
	content := addLineNumbers(page, start, maxLineLength)
	out := map[string]any{"content": content, "total_lines": total, "file_size": fileSize}
	truncated := end < total
	if truncated {
		out["truncated"] = true
		out["hint"] = fmt.Sprintf("Use offset=%d to continue reading (showing %d-%d of %d lines)", end+1, start, end, total)
	}
	if metaTrim, meta := applyCharBudget(content, start, total, maxReadChars); meta != nil {
		out["content"] = metaTrim
		for k, v := range meta {
			out[k] = v
		}
		content = metaTrim
		truncated = true
	}
	if fileSize > 512_000 && limit > 200 && truncated {
		if _, ok := out["_hint"]; !ok {
			out["_hint"] = fmt.Sprintf("This file is large (%s bytes). Consider reading only the section you need with offset and limit to keep context usage efficient.", commaInt(int(fileSize)))
		}
	}
	return finishReadResult(out, rawPath, path, start, limit, fileSize, truncated, content, env)
}

func finishReadResult(out map[string]any, rawPath, path string, offset, limit int, fileSize int64, truncated bool, content string, env Env) string {
	resolved := resolveExistingOrJoin(path)
	size, mtime, sum, _, _ := fileInfoSum(resolved)
	if size == 0 {
		size = fileSize
	}
	version := fileVersion(size, mtime, sum)
	if hits, repeat := env.state().checkDedup(resolved, offset, limit, version); repeat {
		if hits >= 2 {
			return officialJSON(map[string]any{
				"error": "BLOCKED: You have called read_file on this exact region " +
					fmt.Sprintf("%d", hits+1) + " times and the file has NOT changed. STOP calling read_file for " +
					"this path — the content from your earlier read_file result in this conversation is " +
					"still current. Proceed with your task using the information you already have.",
				"path":         rawPath,
				"already_read": hits + 1,
			})
		}
		return officialJSON(map[string]any{
			"status":           "unchanged",
			"message":          readDedupStatusMessage,
			"path":             rawPath,
			"dedup":            true,
			"content_returned": false,
		})
	}
	unredacted := content
	if content != "" {
		content = redactSensitiveText(content, isSecretFileArg(resolved))
		out["content"] = content
	}
	redacted := content != unredacted
	if redacted {
		// A redacted page must not bless a later overwrite (sentinel is not round-trippable).
	} else if !truncated && offset == 1 {
		recordFullRead(path, env, fileSize)
	}
	env.state().markReadServed(resolved, offset, limit, version)
	return officialJSON(out)
}

func describeBinary(sample []byte, fileSize int64) string {
	kind := identifyBinary(sample)
	var size string
	switch {
	case fileSize >= 1024*1024:
		size = fmt.Sprintf("%.1f MB", float64(fileSize)/(1024*1024))
	case fileSize >= 1024:
		size = fmt.Sprintf("%.1f KB", float64(fileSize)/1024)
	default:
		size = fmt.Sprintf("%d bytes", fileSize)
	}
	return fmt.Sprintf("Binary file (%s, %s) — cannot display as text.", kind, size)
}

func identifyBinary(sample []byte) string {
	switch {
	case bytesHasPrefix(sample, []byte("\x89PNG")):
		return "PNG image data"
	case bytesHasPrefix(sample, []byte{0xff, 0xd8, 0xff}):
		return "JPEG image data"
	case bytesHasPrefix(sample, []byte("%PDF")):
		return "PDF document"
	case bytesHasPrefix(sample, []byte("GIF8")):
		return "GIF image data"
	case bytesHasPrefix(sample, []byte("PK")):
		return "Zip archive data"
	case bytesHasPrefix(sample, []byte{0x7f, 'E', 'L', 'F'}):
		return "ELF binary"
	default:
		return "data"
	}
}

func bytesHasPrefix(b, pfx []byte) bool {
	if len(b) < len(pfx) {
		return false
	}
	for i := range pfx {
		if b[i] != pfx[i] {
			return false
		}
	}
	return true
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
		it := item{name: e.Name(), typ: "file", size: info.Size(), mtime: info.ModTime().Format("2006-01-02 15:04")}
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
	header := fmt.Sprintf("%s: %d entries (%d dirs, %d other). size  mtime  name", path, len(items), dirs, len(items)-dirs)
	rows := []string{header}
	shown := 0
	used := len(header)
	capN := dirListingMax
	for _, it := range items {
		if shown >= capN {
			break
		}
		row := dirRow(it.size, it.mtime, it.name, it.typ, it.target)
		if used+1+len(row) > maxReadChars && len(rows) > 1 {
			break
		}
		rows = append(rows, row)
		used += 1 + len(row)
		shown++
	}
	out := map[string]any{
		"path": path, "is_directory": true, "total_entries": len(items),
		"content": strings.Join(rows, "\n"),
	}
	if len(items) > shown {
		out["truncated"] = true
		out["hint"] = fmt.Sprintf("Showing %d of %d entries. Use search_files with target='files' and a glob to narrow it.", shown, len(items))
	}
	_ = time.Time{}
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
