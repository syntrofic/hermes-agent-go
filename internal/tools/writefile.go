package tools

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// WriteFile implements official write_file with the official guard order,
// stale-overwrite blocker, parent mkdir, and official JSON spacing.
func WriteFile(args map[string]any, env Env) string {
	raw := argString(args, "path", "")
	if strings.TrimSpace(raw) == "" {
		return officialJSON(map[string]any{"error": "path is required"})
	}
	content, ok := argStringOrMissing(args, "content")
	if !ok {
		return officialJSON(map[string]any{"error": "content is required"})
	}
	g, errMsg := runWriteGuards(raw, content, env, false)
	if errMsg != "" {
		return officialJSON(map[string]any{"error": errMsg})
	}
	size, mtime, sum, exists, err := fileInfoSum(g.Resolved)
	if err != nil && exists {
		return officialJSON(map[string]any{"error": "Failed to write file: " + err.Error()})
	}
	if reason := env.state().staleOverwriteReason(g.Resolved, raw, size, mtime, sum, exists); reason != "" {
		return officialJSON(staleWriteRefusal(raw, reason, g.Resolved))
	}
	if msg := refuseInvalidJSON(g.Resolved, content); msg != "" {
		return officialJSON(map[string]any{"error": msg})
	}
	dirsCreated, werr := atomicWriteFile(g.Expanded, []byte(content))
	if werr != nil {
		return officialJSON(map[string]any{"error": "Failed to write file: " + werr.Error()})
	}
	resolved := resolveExistingOrJoin(g.Expanded)
	nsize, nmtime, nsum, _, _ := fileInfoSum(resolved)
	env.state().recordFull(resolved, nsize, nmtime, nsum)
	return officialJSON(map[string]any{
		"success":        true,
		"bytes_written":  len([]byte(content)),
		"dirs_created":   dirsCreated,
		"resolved_path":  resolved,
		"files_modified": []string{resolved},
	})
}

func argStringOrMissing(args map[string]any, key string) (string, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", false
	}
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	return s, true
}

func refuseInvalidJSON(path, content string) string {
	if strings.ToLower(filepath.Ext(path)) != ".json" {
		return ""
	}
	if strings.TrimSpace(content) == "" {
		return ""
	}
	if !json.Valid([]byte(content)) {
		return "Refusing to write invalid JSON to '" + path + "'. Fix the syntax and retry."
	}
	return ""
}

func atomicWriteFile(path string, data []byte) (dirsCreated bool, err error) {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if _, e := os.Stat(dir); e != nil {
			if os.IsNotExist(e) {
				if e := os.MkdirAll(dir, 0o755); e != nil {
					return false, e
				}
				dirsCreated = true
			} else {
				return false, e
			}
		} else {
			dirsCreated = true
		}
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(dir, ".hermes-write-"+hex.EncodeToString(rnd[:])+".tmp")
	if e := os.WriteFile(tmp, data, 0o644); e != nil {
		return dirsCreated, e
	}
	if e := os.Rename(tmp, path); e != nil {
		_ = os.Remove(tmp)
		return dirsCreated, e
	}
	return dirsCreated, nil
}
