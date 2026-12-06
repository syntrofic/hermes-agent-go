package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const patchShapeError = "patch takes one of two shapes: path + old_string + new_string (find-and-replace), " +
	"or patch alone (a V4A '*** Begin Patch' ... '*** End Patch' body). Send one and leave " +
	"the other's fields out."

const alreadyAppliedNote = "File already contains the target text — the edit " +
	"appears to be already applied to %s. No write " +
	"performed; do not re-send this patch."

// Patch implements official find-and-replace patch (REPLACE) and V4A body mode.
func Patch(args map[string]any, env Env) string {
	switch patchShape(args) {
	case "v4a":
		body, _ := args["patch"].(string)
		ops, perr := parseV4APatch(body)
		if perr != "" {
			return officialJSON(map[string]any{"success": false, "error": perr})
		}
		return officialJSON(applyV4APatch(ops, env))
	case "":
		return officialJSON(map[string]any{"error": patchShapeError})
	}
	raw := argString(args, "path", "")
	if strings.TrimSpace(raw) == "" {
		return officialJSON(map[string]any{"error": "path is required"})
	}
	oldS, oldOK := argStringOrMissing(args, "old_string")
	newS, newOK := argStringOrMissing(args, "new_string")
	if !oldOK {
		oldS = ""
	}
	if !newOK {
		newS = ""
	}
	if oldS == "" {
		return officialJSON(map[string]any{"error": emptyOldStringError})
	}
	replaceAll := argBool(args, "replace_all", false)
	g, errMsg := runWriteGuards(raw, newS, env, true)
	if errMsg != "" {
		return officialJSON(map[string]any{"error": errMsg})
	}
	data, err := os.ReadFile(g.Resolved)
	if err != nil {
		if os.IsNotExist(err) {
			return officialJSON(map[string]any{"error": "Failed to read file: " + g.Resolved})
		}
		return officialJSON(map[string]any{"error": "Failed to read file: " + err.Error()})
	}
	content := string(data)
	if strings.HasPrefix(content, "\ufeff") {
		content = strings.TrimPrefix(content, "\ufeff")
	}
	fres, notes := fuzzyFindAndReplaceNotes(content, oldS, newS, replaceAll)
	if fres.Error != "" || fres.Count == 0 {
		if isAlreadyApplied(content, oldS, newS) {
			return officialJSON(map[string]any{
				"success":   true,
				"no_change": true,
				"note":      fmt.Sprintf(alreadyAppliedNote, raw),
			})
		}
		msg := fres.Error
		if msg == "" {
			msg = "Could not find match for old_string in " + g.Resolved
		}
		msg += formatNoMatchHint(msg, fres.Count, oldS, content)
		out := map[string]any{"error": msg}
		return officialJSON(out)
	}
	newContent, count := fres.Content, fres.Count
	_ = count
	if _, werr := atomicWriteFile(g.Expanded, []byte(newContent)); werr != nil {
		return officialJSON(map[string]any{"error": "Failed to write changes: " + werr.Error()})
	}
	resolved := resolveExistingOrJoin(g.Expanded)
	nsize, nmtime, nsum, _, _ := fileInfoSum(resolved)
	st := env.state()
	st.mu.Lock()
	cur, ok := st.baselines[resolved]
	st.mu.Unlock()
	if ok && cur.Full {
		st.recordFull(resolved, nsize, nmtime, nsum)
	} else {
		st.recordBlindPatch(resolved)
	}
	noteParts := append([]string(nil), notes...)
	if bn := boundaryNote([]string{fres.Strategy}); bn != "" {
		noteParts = append(noteParts, bn)
	}
	res := map[string]any{
		"success":        true,
		"diff":           unifiedDiff(content, newContent, resolved),
		"files_modified": []string{resolved},
		"resolved_path":  resolved,
	}
	if len(noteParts) > 0 {
		res["note"] = strings.Join(noteParts, "\n")
	}
	if fres.Strategy != "" && fres.Strategy != "exact" {
		res["strategy"] = fres.Strategy
	}
	return officialJSON(res)
}

func patchShape(args map[string]any) string {
	body, _ := args["patch"].(string)
	v4a := strings.TrimSpace(body) != ""
	_, hasOld := args["old_string"]
	pathS, _ := args["path"].(string)
	replace := strings.TrimSpace(pathS) != "" || hasOld
	if v4a != replace {
		if v4a {
			return "v4a"
		}
		return "replace"
	}
	if !v4a {
		return ""
	}
	mode, _ := args["mode"].(string)
	switch mode {
	case "replace":
		return "replace"
	case "patch":
		return "v4a"
	default:
		return ""
	}
}

func exactFindAndReplace(content, oldS, newS string, replaceAll bool) (string, int, string) {
	if oldS == "" {
		return content, 0, "old_string is empty — nothing to match. Set old_string to the exact text to find."
	}
	count := strings.Count(content, oldS)
	if count == 0 {
		return content, 0, ""
	}
	if count > 1 && !replaceAll {
		locs := formatMatchLocations(content, oldS)
		return content, 0, fmt.Sprintf("Found %d matches for old_string. Provide more context to make it unique, or use replace_all=True. Matches:\n%s", count, locs)
	}
	if replaceAll {
		return strings.ReplaceAll(content, oldS, newS), count, ""
	}
	return strings.Replace(content, oldS, newS, 1), 1, ""
}

func formatMatchLocations(content, oldS string) string {
	capN := 5
	var rows []string
	start, found, total := 0, 0, 0
	for oldS != "" {
		i := strings.Index(content[start:], oldS)
		if i < 0 {
			break
		}
		abs := start + i
		total++
		if found < capN {
			lineNo := strings.Count(content[:abs], "\n") + 1
			ls := strings.LastIndex(content[:abs], "\n") + 1
			le := strings.Index(content[ls:], "\n")
			if le < 0 {
				le = len(content) - ls
			}
			snippet := strings.TrimSpace(content[ls : ls+le])
			if len(snippet) > 80 {
				snippet = snippet[:77] + "..."
			}
			rows = append(rows, fmt.Sprintf("  L%d: %s", lineNo, snippet))
			found++
		}
		start = abs + len(oldS)
	}
	if total > capN {
		rows = append(rows, fmt.Sprintf("  ... and %d more", total-capN))
	}
	return strings.Join(rows, "\n")
}

func unifiedDiff(oldC, newC, path string) string {
	base := filepath.Base(path)
	oldLines := splitKeep(oldC)
	newLines := splitKeep(newC)
	var b strings.Builder
	b.WriteString("--- a/" + base + "\n+++ b/" + base + "\n")
	b.WriteString(fmt.Sprintf("@@ -1,%d +1,%d @@\n", len(oldLines), len(newLines)))
	oi, ni := 0, 0
	for oi < len(oldLines) || ni < len(newLines) {
		if oi < len(oldLines) && ni < len(newLines) && oldLines[oi] == newLines[ni] {
			b.WriteString(" " + oldLines[oi] + "\n")
			oi++
			ni++
			continue
		}
		if oi < len(oldLines) {
			found := -1
			for j := ni; j < len(newLines) && j < ni+20; j++ {
				if newLines[j] == oldLines[oi] {
					found = j
					break
				}
			}
			if found > ni {
				for ni < found {
					b.WriteString("+" + newLines[ni] + "\n")
					ni++
				}
				continue
			}
		}
		if ni < len(newLines) {
			found := -1
			for j := oi; j < len(oldLines) && j < oi+20; j++ {
				if oldLines[j] == newLines[ni] {
					found = j
					break
				}
			}
			if found > oi {
				for oi < found {
					b.WriteString("-" + oldLines[oi] + "\n")
					oi++
				}
				continue
			}
		}
		if oi < len(oldLines) && ni < len(newLines) {
			b.WriteString("-" + oldLines[oi] + "\n+" + newLines[ni] + "\n")
			oi++
			ni++
			continue
		}
		if oi < len(oldLines) {
			b.WriteString("-" + oldLines[oi] + "\n")
			oi++
			continue
		}
		b.WriteString("+" + newLines[ni] + "\n")
		ni++
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func splitKeep(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func argBool(args map[string]any, key string, def bool) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off", "":
			return false
		}
	case float64:
		return t != 0
	case int:
		return t != 0
	}
	return def
}
