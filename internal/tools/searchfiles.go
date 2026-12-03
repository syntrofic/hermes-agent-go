package tools

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	defaultSearchLimit  = 50
	defaultSearchOffset = 0
	maxSearchScan       = 2000
)

// SearchFiles is a guarded subset of official search_files (host cwd tree, no shell).
func SearchFiles(args map[string]any, env Env) string {
	pattern := argString(args, "pattern", "")
	if strings.TrimSpace(pattern) == "" {
		return officialJSON(map[string]any{"error": "pattern is required"})
	}
	target := argString(args, "target", "content")
	if target == "" {
		target = "content"
	}
	root := expandPath(argString(args, "path", "."), env.Cwd, env.Home)
	limit := argInt(args, "limit", defaultSearchLimit)
	offset := argInt(args, "offset", defaultSearchOffset)
	if limit < 1 {
		limit = 1
	}
	if offset < 0 {
		offset = 0
	}
	st, err := os.Stat(root)
	if err != nil {
		return officialJSON(map[string]any{"error": "Path not found: " + argString(args, "path", ".")})
	}

	if target == "files" {
		return searchFileNames(root, st, pattern, offset, limit)
	}
	fileGlob := argString(args, "file_glob", "")
	outputMode := argString(args, "output_mode", "content")
	contextN := argInt(args, "context", 0)
	return searchContent(root, st, pattern, fileGlob, outputMode, contextN, offset, limit)
}

func searchFileNames(root string, st os.FileInfo, pattern string, offset, limit int) string {
	g := pattern
	// Treat a regex-looking pattern as a glob if it has no unescaped regex meta besides *?.
	var names []string
	scan := 0
	walkErr := walkReadable(root, st, func(path string, d os.DirEntry) {
		if scan >= maxSearchScan {
			return
		}
		if d.IsDir() {
			return
		}
		scan++
		base := d.Name()
		ok, err := filepath.Match(g, base)
		if err != nil {
			// fallback: substring
			ok = strings.Contains(strings.ToLower(base), strings.ToLower(strings.Trim(g, "*")))
		}
		if !ok {
			// also try match against path relative to root
			rel, _ := filepath.Rel(root, path)
			ok, _ = filepath.Match(g, rel)
		}
		if ok {
			names = append(names, path)
		}
	})
	if walkErr != nil && len(names) == 0 {
		return officialJSON(map[string]any{"error": walkErr.Error()})
	}
	total := len(names)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := names[offset:end]
	out := map[string]any{"target": "files", "matches": page, "count": total}
	if end < total {
		out["truncated"] = true
		out["hint"] = "Use offset to continue."
	}
	return officialJSON(out)
}

func searchContent(root string, st os.FileInfo, pattern, fileGlob, mode string, contextN, offset, limit int) string {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return officialJSON(map[string]any{"error": "Invalid regex pattern: " + err.Error()})
	}
	type hit struct {
		Path    string `json:"path"`
		Line    int    `json:"line,omitempty"`
		Text    string `json:"text,omitempty"`
		Matches int    `json:"matches,omitempty"`
	}
	var hits []hit
	counts := map[string]int{}
	scan := 0
	_ = walkReadable(root, st, func(path string, d os.DirEntry) {
		if len(hits) >= offset+limit && mode != "count" {
			return
		}
		if d.IsDir() {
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
			hits = append(hits, hit{Path: path, Line: i + 1, Text: line})
		}
	})
	if mode == "count" {
		var rows []hit
		for p, c := range counts {
			rows = append(rows, hit{Path: p, Matches: c})
		}
		hits = rows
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
	out := map[string]any{"target": "content", "output_mode": mode, "matches": page, "count": total}
	if end < total {
		out["truncated"] = true
	}
	_ = contextN // context lines deferred (P5 typography)
	return officialJSON(out)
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
