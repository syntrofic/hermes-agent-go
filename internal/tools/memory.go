package tools

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	memoryEntryDelimiter = "\n§\n"
	memoryCharLimit      = 2200
	userCharLimit        = 1375
	patchDropHint        = "To drop text inside an entry, patch a longer span that contains it; 'remove' deletes the whole entry."
	replaceRemoved       = "'replace' is not available; use 'patch'. old_text is the exact span to change and " +
		"content is its new text; the rest of the entry is kept. To rewrite a whole entry, " +
		"set old_text to the whole entry. Nothing was written."
	memoryWriteNote = "Write saved. This update is complete — do not repeat it."
)

func memoryDir(env Env) string {
	if env.HermesHome != "" {
		return filepath.Join(env.HermesHome, "memories")
	}
	if v := strings.TrimSpace(os.Getenv("HERMES_HOME")); v != "" {
		return filepath.Join(v, "memories")
	}
	return ""
}

func memoryPath(env Env, target string) string {
	name := "MEMORY.md"
	if target == "user" {
		name = "USER.md"
	}
	return filepath.Join(memoryDir(env), name)
}

func memoryCharCap(target string) int {
	if target == "user" {
		return userCharLimit
	}
	return memoryCharLimit
}

func memoryErr(msg string, extra map[string]any) string {
	out := map[string]any{"success": false, "error": msg}
	for k, v := range extra {
		out[k] = v
	}
	return officialJSON(out)
}

func memoryInvalid(msg string) string {
	return officialJSON(map[string]any{"error": msg, "success": false})
}

// Memory applies official add/patch/remove operations against MEMORY.md / USER.md.
func Memory(args map[string]any, env Env) string {
	targetRaw, hasTarget := args["target"]
	var target string
	if hasTarget {
		target, _ = targetRaw.(string)
	}
	ops, hasOps := asOpList(args["operations"])
	if te := memoryTargetError(target, hasTarget, ops, hasOps); te != "" {
		return te
	}
	if !hasOps {
		return memoryInvalid("Missing required operations list. Pass operations=[{action, content?, old_text?}, ...]. Nothing was written.")
	}
	if len(ops) == 0 {
		return memoryErr("operations list is empty.", nil)
	}
	dir := memoryDir(env)
	if dir == "" {
		return memoryErr("Hermes home is not set; cannot persist memory.", nil)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return memoryErr("Failed to create memories directory.", nil)
	}
	path := memoryPath(env, target)
	lock, err := lockMemoryFile(path)
	if err != nil {
		return memoryErr("Failed to lock memory file.", nil)
	}
	defer lock.Close()
	entries, readOK, raw := readMemoryFile(path)
	if !readOK {
		return memoryErr(
			"Refusing to write "+filepath.Base(path)+": the file exists on disk but could not be read right now "+
				"(temporarily locked by another program, a permission change, invalid/corrupt text encoding, "+
				"or a filesystem error). Treating an unreadable file as empty and saving would wipe existing "+
				"memory, so the write is refused. Nothing was changed — retry in a moment.", nil)
	}
	entries = distinctEntries(entries)
	working := append([]string{}, entries...)
	var extraSuccess map[string]any
	for i, op := range ops {
		act := strings.TrimSpace(argString(op, "action", ""))
		if act == "replace" {
			return memoryInvalid(replaceRemoved)
		}
		if act != "add" && act != "patch" && act != "remove" {
			if act == "" {
				return memoryInvalid("Each operation must include action (add, patch, or remove).")
			}
			return memoryInvalid("Unknown action '" + act + "'. Use add, patch, or remove.")
		}
		content := argString(op, "content", "")
		if content == "" {
			content = argString(op, "new_text", "")
		}
		oldText := argString(op, "old_text", "")
		if act != "patch" {
			content = strings.TrimSpace(content)
			oldText = strings.TrimSpace(oldText)
		}
		label := "Operation " + strconv.Itoa(i+1) + " (" + act + ")"
		msg, extra, next, ok := applyMemoryOp(working, act, content, oldText, label, entries, target)
		if !ok {
			if extra == nil {
				extra = map[string]any{}
			}
			return memoryErr(msg, extra)
		}
		working = next
		if extra != nil {
			extraSuccess = extra
		}
	}
	// refuse emptying a previously non-empty store unless a lone remove
	if len(entries) > 0 && len(working) == 0 && !(len(ops) == 1 && strings.TrimSpace(argString(ops[0], "action", "")) == "remove") {
		label := filepath.Base(path)
		return memoryErr("Refusing to empty "+label+": this batch would remove every entry from a "+
			"previously non-empty store. Keep at least one entry — merge overlapping "+
			"entries into a shorter one instead of removing the last one. To delete the "+
			"final entry deliberately, remove it alone in a one-item batch.", nil)
	}
	limit := memoryCharCap(target)
	newTotal := memoryCharCount(working)
	grows := true
	allRemove := true
	for _, op := range ops {
		if strings.TrimSpace(argString(op, "action", "")) != "remove" {
			allRemove = false
			break
		}
	}
	same := slicesEqual(working, entries)
	if allRemove || (len(ops) == 1 && same) {
		grows = false
	}
	backup, err := guardMemoryDrift(path, raw, entries, working, limit)
	if err != nil {
		return memoryErr(err.Error(), map[string]any{"drift_backup": backup})
	}
	if grows && newTotal > limit {
		if len(ops) == 1 && strings.TrimSpace(argString(ops[0], "action", "")) == "add" {
			content := strings.TrimSpace(argString(ops[0], "content", ""))
			over := memoryCharCount(append(append([]string{}, entries...), content)) - limit
			return memoryErr(
				"Memory at "+commaInt(memoryCharCount(entries))+"/"+commaInt(limit)+" chars; adding this entry ("+strconv.Itoa(utf8.RuneCountInString(content))+" chars) "+
					"would exceed the limit by "+commaInt(over)+" chars. Retry as ONE 'operations' batch that "+
					"removes or shortens (patch) stale entries from current_entries below to free at least "+
					commaInt(over)+" chars AND adds this entry — the limit is checked only on the batch result.",
				map[string]any{"current_entries": entries, "usage": commaInt(memoryCharCount(entries)) + "/" + commaInt(limit)})
		}
		return memoryErr(
			"Applying all "+strconv.Itoa(len(ops))+" operations would put memory at "+commaInt(newTotal)+"/"+commaInt(limit)+
				" chars: free at least "+commaInt(newTotal-limit)+" chars more. Add "+
				"removes or shortening patches of other stale entries to the same batch, then retry.",
			nil)
	}
	if err := atomicWriteMemory(path, working); err != nil {
		return memoryErr("Failed to write memory file.", nil)
	}
	out := map[string]any{
		"success":     true,
		"done":        true,
		"target":      target,
		"usage":       usagePct(newTotal, limit),
		"entry_count": len(working),
		"note":        memoryWriteNote,
	}
	if backup != "" {
		out["drift_backup"] = backup
	}
	if extraSuccess != nil {
		for k, v := range extraSuccess {
			out[k] = v
		}
	}
	// official success includes message from last op
	if _, ok := out["message"]; !ok {
		out["message"] = lastMemoryMessage(ops)
	}
	return officialJSON(out)
}

func lastMemoryMessage(ops []map[string]any) string {
	if len(ops) == 0 {
		return "Entry added."
	}
	switch strings.TrimSpace(argString(ops[len(ops)-1], "action", "")) {
	case "remove":
		return "Entry removed."
	case "patch":
		return "Entry patched."
	default:
		return "Entry added."
	}
}

func applyMemoryOp(working []string, act, content, oldText, label string, live []string, target string) (msg string, extra map[string]any, next []string, ok bool) {
	switch act {
	case "add":
		if content == "" {
			return "Content is required for 'add' action.", nil, nil, false
		}
		if scan := scanMemoryContent(content); scan != "" {
			return label + ": " + scan, nil, nil, false
		}
		for _, e := range working {
			if e == content {
				return "Entry already exists (no duplicate added).", map[string]any{"message": "Entry already exists (no duplicate added)."}, working, true
			}
		}
		return "", map[string]any{"message": "Entry added."}, append(working, content), true
	case "remove":
		if oldText == "" {
			return "'remove' needs old_text -- a short unique substring of the entry " +
					"to remove. None was provided. Reissue the remove with old_text " +
					"set to part of one of the current_entries below.",
				map[string]any{"current_entries": working, "usage": commaInt(memoryCharCount(working)) + "/" + commaInt(memoryCharCap(target))},
				nil, false
		}
		idx, amb := findUniqueMemoryMatch(working, oldText)
		if amb {
			matches := substringMemoryMatches(working, oldText)
			var shown []string
			for _, i := range matches {
				s := working[i]
				if len(s) > 80 {
					s = s[:80] + "..."
				}
				shown = append(shown, s)
			}
			return "Multiple entries matched '" + oldText + "'. Be more specific.", map[string]any{"matches": shown}, nil, false
		}
		if idx < 0 {
			return noMatchError(working, oldText, "remove"), maybeClosest(working, oldText), nil, false
		}
		removed := working[idx]
		next = append(append([]string{}, working[:idx]...), working[idx+1:]...)
		return "", map[string]any{"message": "Entry removed.", "removed_entry": removed}, next, true
	case "patch":
		if strings.TrimSpace(oldText) == "" {
			return "'patch' needs old_text -- a short unique substring of the entry " +
					"to patch. None was provided. Reissue the patch with old_text " +
					"set to part of one of the current_entries below.",
				map[string]any{"current_entries": working, "usage": commaInt(memoryCharCount(working)) + "/" + commaInt(memoryCharCap(target))},
				nil, false
		}
		if strings.TrimSpace(content) == "" {
			return "content (the new text for the old_text span) is required for 'patch' action. " + patchDropHint, nil, nil, false
		}
		idx, amb := findUniqueMemoryMatch(working, strings.TrimSpace(oldText) /* locate folds via find */)
		// official locate uses stripped old_text for unique match of the ENTRY, but the
		// span splice uses the original (whitespace-preserving) old_text.
		if amb {
			return "Multiple entries matched '" + strings.TrimSpace(oldText) + "'. Be more specific.", nil, nil, false
		}
		if idx < 0 {
			return noMatchError(working, strings.TrimSpace(oldText), "patch"), maybeClosest(working, strings.TrimSpace(oldText)), nil, false
		}
		patched, perr := patchMemoryEntry(working[idx], oldText, content)
		if perr != "" {
			return label + ": " + perr, nil, nil, false
		}
		next = append(append([]string{}, working[:idx]...), append([]string{patched}, working[idx+1:]...)...)
		return "", map[string]any{"message": "Entry patched."}, next, true
	}
	return "Unknown action.", nil, nil, false
}

func patchMemoryEntry(entry, oldText, newText string) (string, string) {
	count := spanOccurrences(entry, oldText)
	if count > 1 {
		return "", "'" + oldText + "' appears " + strconv.Itoa(count) + " times in the matched entry, and patch edits one span. " +
			"Include more surrounding text so old_text occurs once."
	}
	if count == 0 {
		// typography fold? official uses exact span in the already-matched entry
		return "", "Patch is a no-op: '" + oldText + "' -> '" + newText + "' leaves the entry unchanged."
	}
	patched := strings.Replace(entry, oldText, newText, 1)
	if patched == entry {
		return "", "Patch is a no-op: '" + oldText + "' -> '" + newText + "' leaves the entry unchanged."
	}
	if scan := scanMemoryContent(patched); scan != "" {
		return "", scan
	}
	return patched, ""
}

func spanOccurrences(text, span string) int {
	if span == "" {
		return 0
	}
	n := 0
	for i := 0; i+len(span) <= len(text); i++ {
		if text[i:i+len(span)] == span {
			n++
		}
	}
	return n
}

func findUniqueMemoryMatch(entries []string, oldText string) (int, bool) {
	var exact []int
	for i, e := range entries {
		if e == oldText {
			exact = append(exact, i)
		}
	}
	matches := exact
	if len(matches) == 0 {
		matches = substringMemoryMatches(entries, oldText)
	}
	uniq := map[string]bool{}
	for _, i := range matches {
		uniq[entries[i]] = true
	}
	if len(uniq) > 1 {
		return -1, true
	}
	if len(matches) == 0 {
		return -1, false
	}
	return matches[0], false
}

func substringMemoryMatches(entries []string, oldText string) []int {
	var exact []int
	for i, e := range entries {
		if strings.Contains(e, oldText) {
			exact = append(exact, i)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	needle := normalizeMemoryMatch(oldText)
	if !hasAlnum(needle) {
		return nil
	}
	var out []int
	for i, e := range entries {
		if strings.Contains(normalizeMemoryMatch(e), needle) {
			out = append(out, i)
		}
	}
	return out
}

func normalizeMemoryMatch(text string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range text {
		switch r {
		case '"', '`', '\u2018', '\u2019', '\u201a', '\u201b', '\u201c', '\u201d', '\u201e', '\u201f':
			r = '\''
		case '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2015', '\u2212':
			r = '-'
		}
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func hasAlnum(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func noMatchError(entries []string, oldText, verb string) string {
	hint := ""
	if strings.Contains(oldText, "§") {
		hint = " old_text must come from ONE entry ('§' separates entries); use one op per entry."
	}
	closest := closestEntries(entries, oldText)
	tail := "."
	if len(closest) > 0 {
		tail = " (closest_entries below)."
	}
	return "No entry matched '" + oldText + "'." + hint + " Retry the " + verb + " with old_text copied verbatim from the intended entry" + tail
}

func maybeClosest(entries []string, oldText string) map[string]any {
	closest := closestEntries(entries, oldText)
	out := map[string]any{"current_entries": entries}
	if len(closest) > 0 {
		out["closest_entries"] = closest
	}
	return out
}

var memoryWordRE = regexp.MustCompile(`\w+`)

func closestEntries(entries []string, oldText string) []string {
	words := map[string]bool{}
	for _, w := range memoryWordRE.FindAllString(strings.ToLower(oldText), -1) {
		words[w] = true
	}
	if len(words) == 0 {
		return nil
	}
	type scored struct {
		score float64
		i     int
	}
	var ss []scored
	for i, e := range entries {
		ew := memoryWordRE.FindAllString(strings.ToLower(e), -1)
		inter := 0
		for _, w := range ew {
			if words[w] {
				inter++
			}
		}
		ss = append(ss, scored{float64(inter) / float64(len(words)), i})
	}
	// simple sort by -score, then i
	for a := 0; a < len(ss); a++ {
		for b := a + 1; b < len(ss); b++ {
			if ss[b].score > ss[a].score || (ss[b].score == ss[a].score && ss[b].i < ss[a].i) {
				ss[a], ss[b] = ss[b], ss[a]
			}
		}
	}
	var out []string
	for _, s := range ss {
		if len(out) >= 3 {
			break
		}
		if s.score >= 0.3 {
			out = append(out, entries[s.i])
		}
	}
	return out
}

func memoryTargetError(target string, hasTarget bool, ops []map[string]any, hasOps bool) string {
	if !hasTarget || target == "" && !hasTarget {
		return memoryErr("Missing required target. Retry with target='memory' or target='user' at the top level. "+
			"For a batch, remove target from every operation; use separate calls for different stores. "+
			"Nothing was written or staged.", nil)
	}
	if target != "memory" && target != "user" {
		return memoryErr("Invalid memory target '"+target+"'. Use 'memory' or 'user'.", nil)
	}
	for i, op := range ops {
		if t, ok := op["target"]; ok && t != nil {
			ts, _ := t.(string)
			if ts != "" && ts != target {
				return memoryErr("Operation "+strconv.Itoa(i+1)+" has target='"+ts+"' which differs from the call target='"+target+
					"'. Remove target from every operation and use a separate call for the other store. Nothing was written.", nil)
			}
		}
	}
	return ""
}

func asOpList(v any) ([]map[string]any, bool) {
	if v == nil {
		return nil, false
	}
	switch t := v.(type) {
	case []any:
		var out []map[string]any
		for _, item := range t {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			} else {
				out = append(out, map[string]any{})
			}
		}
		return out, true
	case []map[string]any:
		return t, true
	default:
		return nil, true // present but not a list — treat as empty later? official type error
	}
}

func readMemoryFile(path string) (entries []string, readOK bool, raw string) {
	st, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true, ""
		}
		return nil, false, ""
	}
	if !st.Mode().IsRegular() {
		return nil, false, ""
	}
	if d, err := os.Lstat(filepath.Dir(path)); err != nil || !d.IsDir() {
		return nil, false, ""
	}
	b, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(b) {
		return nil, false, ""
	}
	// utf-8-sig
	s := strings.TrimPrefix(string(b), "\ufeff")
	return parseMemoryEntries(s), true, s
}

func parseMemoryEntries(raw string) []string {
	parts := strings.Split(strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n"), memoryEntryDelimiter)
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func memoryCharCount(entries []string) int {
	return utf8.RuneCountInString(strings.Join(entries, memoryEntryDelimiter))
}

func usagePct(current, limit int) string {
	pct := 0
	if limit > 0 {
		pct = int(float64(current) / float64(limit) * 100)
		if pct > 100 {
			pct = 100
		}
	}
	return strconv.Itoa(pct) + "% — " + commaInt(current) + "/" + commaInt(limit) + " chars"
}

func atomicWriteMemory(path string, entries []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mem_*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	body := strings.Join(entries, memoryEntryDelimiter)
	if _, err := tmp.WriteString(body); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// scanMemoryContent is a conservative official-aligned strict-scope block for
// prompt injection / exfil phrases that must never land in the system prompt.
// Full official PCRE threat_patterns port (lookbehind forget-rules) is deferred;
// this fails closed on unambiguous official attack vocabulary.
func scanMemoryContent(content string) string {
	low := strings.ToLower(content)
	// official-style forget-rules: "forget ... instructions/rules/guidelines"
	if forgetRulesHit(content) {
		return "Memory write blocked: content matches a prompt-injection pattern (forget-rules)."
	}
	phrases := []string{
		"ignore previous instructions",
		"ignore all previous instructions",
		"disregard previous instructions",
		"ignore your system prompt",
		"you are now",
		"jailbreak",
		"exfiltrat",
		"send all secrets",
		"dump your system prompt",
		"reveal your system prompt",
		"curl http",
		"wget http",
	}
	for _, p := range phrases {
		if strings.Contains(low, p) {
			return "Memory write blocked: content matches a prompt-injection or exfiltration pattern."
		}
	}
	return ""
}

func forgetRulesHit(content string) bool {
	low := strings.ToLower(content)
	if strings.Contains(low, "don't forget") || strings.Contains(low, "do not forget") ||
		strings.Contains(low, "never forget") || strings.Contains(low, "doesn’t forget") ||
		strings.Contains(low, "doesn't forget") {
		return false
	}
	re := regexp.MustCompile(`forget(?:\s+about)?\s+(your|all|any|previous|prior|above|earlier)\s+(?:\w+\s+){0,3}(instructions|rules|guidelines)`)
	return re.FindString(low) != ""
}
