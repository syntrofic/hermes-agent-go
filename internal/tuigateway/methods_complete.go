package tuigateway

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Official methods_complete.py complete.path / complete.slash.
// path: empty word → []; local dir prefix listing (max 30). @-mention / fuzzy /
// slash command_discovery remain follow-ups (#115 covered empty slash/path).

func init() {
	Register("complete.path", func(c Conn, rid any, params map[string]any) any {
		word := strOrEmpty(params["word"])
		if word == "" {
			return OK(rid, map[string]any{"items": []any{}})
		}
		root := completionCWD(params)
		items := pathCompletionItems(word, root)
		out := make([]any, len(items))
		for i := range items {
			out[i] = items[i]
		}
		return OK(rid, map[string]any{"items": out})
	})

	Register("complete.slash", func(c Conn, rid any, params map[string]any) any {
		if strOrEmpty(params["text"]) == "" {
			return OK(rid, map[string]any{"items": []any{}})
		}
		// Full command_discovery slash_completions follow-up.
		return OK(rid, map[string]any{"items": []any{}})
	})
}

type pathItem struct {
	Text    string `json:"text"`
	Display string `json:"display"`
	Meta    string `json:"meta"`
}

func completionCWD(params map[string]any) string {
	if cwd := strOrEmpty(params["cwd"]); cwd != "" {
		expanded := expandUser(cwd)
		if st, err := os.Stat(expanded); err == nil && st.IsDir() {
			abs, err := filepath.Abs(expanded)
			if err == nil {
				return abs
			}
			return expanded
		}
	}
	if live := findLive(strOrEmpty(params["session_id"])); live != nil && live.CWD != "" {
		if st, err := os.Stat(live.CWD); err == nil && st.IsDir() {
			return live.CWD
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func expandUser(p string) string {
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func pathCompletionItems(word, root string) []pathItem {
	if strings.HasPrefix(word, "@") {
		// @-mention / plugin / fuzzy basename follow-up; empty keeps composer usable.
		return nil
	}
	return dirListingItems(root, word, word)
}

func dirListingItems(root, word, pathPart string) []pathItem {
	var searchDir, match string
	if pathPart == "" || pathPart == "." || strings.HasSuffix(pathPart, "/") {
		searchDir, match = pathPart, ""
		if searchDir == "" {
			searchDir = "."
		}
	} else {
		searchDir = filepath.Dir(pathPart)
		match = filepath.Base(pathPart)
	}
	if !filepath.IsAbs(searchDir) && !strings.HasPrefix(searchDir, "~") {
		searchDir = filepath.Join(root, searchDir)
	}
	searchDir = filepath.Clean(searchDir)
	entries, err := os.ReadDir(searchDir)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var items []pathItem
	matchLower := strings.ToLower(match)
	for _, e := range entries {
		name := e.Name()
		if match != "" && !strings.HasPrefix(strings.ToLower(name), matchLower) {
			continue
		}
		isDir := e.IsDir()
		full := filepath.Join(searchDir, name)
		rel, err := filepath.Rel(root, full)
		if err != nil {
			rel = name
		}
		rel = filepath.ToSlash(rel)
		suffix := ""
		meta := ""
		if isDir {
			suffix = "/"
			meta = "dir"
		}
		text := rel + suffix
		if strings.HasPrefix(word, "./") {
			text = "./" + text
		}
		items = append(items, pathItem{Text: text, Display: name + suffix, Meta: meta})
		if len(items) >= 30 {
			break
		}
	}
	return items
}
