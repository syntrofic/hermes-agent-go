package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// V4A operation kinds (official OperationType).
const (
	v4aAdd    = "add"
	v4aUpdate = "update"
	v4aDelete = "delete"
	v4aMove   = "move"
)

type v4aHunkLine struct {
	Prefix  string // " ", "-", or "+"
	Content string
}

type v4aHunk struct {
	ContextHint string
	Lines       []v4aHunkLine
}

type v4aOp struct {
	Operation string
	FilePath  string
	NewPath   string
	Hunks     []v4aHunk
}

var (
	v4aBeginRe = regexp.MustCompile(`(?i)^\*\*\*\s*Begin\s+Patch\s*$`)
	v4aEndRe   = regexp.MustCompile(`(?i)^\*\*\*\s*End\s+Patch\s*$`)
	v4aHintRe  = regexp.MustCompile(`^@@\s*(.+?)\s*@@`)
	v4aOpRes   = []struct {
		kind string
		re   *regexp.Regexp
	}{
		{v4aUpdate, regexp.MustCompile(`(?i)^\*\*\*\s*Update\s+File:\s*(.+)$`)},
		{v4aAdd, regexp.MustCompile(`(?i)^\*\*\*\s*Add\s+File:\s*(.+)$`)},
		{v4aDelete, regexp.MustCompile(`(?i)^\*\*\*\s*Delete\s+File:\s*(.+)$`)},
		{v4aMove, regexp.MustCompile(`(?i)^\*\*\*\s*Move\s+File:\s*(.+?)\s*->\s*(.+)$`)},
	}
)

// parseV4APatch is official parse_v4a_patch.
func parseV4APatch(patchContent string) ([]v4aOp, string) {
	rawLines := strings.Split(patchContent, "\n")
	lines := make([]string, len(rawLines))
	for i, ln := range rawLines {
		lines[i] = strings.TrimSuffix(ln, "\r")
	}
	startIdx := -1
	endIdx := len(lines)
	for i, line := range lines {
		if v4aBeginRe.MatchString(line) {
			startIdx = i
		} else if v4aEndRe.MatchString(line) {
			endIdx = i
			break
		}
	}
	var operations []v4aOp
	var currentOp *v4aOp
	var currentHunk *v4aHunk

	flushHunk := func() {
		if currentOp != nil && currentHunk != nil && len(currentHunk.Lines) > 0 {
			currentOp.Hunks = append(currentOp.Hunks, *currentHunk)
		}
	}
	flush := func() {
		if currentOp != nil {
			flushHunk()
			operations = append(operations, *currentOp)
			currentOp = nil
			currentHunk = nil
		}
	}

	for _, line := range lines[startIdx+1 : endIdx] {
		matched := false
		for _, spec := range v4aOpRes {
			m := spec.re.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			matched = true
			flush()
			op := v4aOp{Operation: spec.kind, FilePath: strings.TrimSpace(m[1])}
			if spec.kind == v4aMove {
				op.NewPath = strings.TrimSpace(m[2])
			}
			if spec.kind == v4aAdd {
				currentHunk = &v4aHunk{}
			} else {
				currentHunk = nil
			}
			if spec.kind == v4aDelete || spec.kind == v4aMove {
				operations = append(operations, op)
				currentOp = nil
			} else {
				currentOp = &op
			}
			break
		}
		if matched {
			continue
		}
		if strings.HasPrefix(line, "@@") {
			if currentOp != nil {
				flushHunk()
				hint := ""
				if hm := v4aHintRe.FindStringSubmatch(line); hm != nil {
					hint = hm[1]
				}
				currentHunk = &v4aHunk{ContextHint: hint}
			}
			continue
		}
		if currentOp != nil && line != "" {
			if currentHunk == nil {
				currentHunk = &v4aHunk{}
			}
			if line[0] == '+' || line[0] == '-' || line[0] == ' ' {
				currentHunk.Lines = append(currentHunk.Lines, v4aHunkLine{Prefix: string(line[0]), Content: line[1:]})
			} else if line[0] != '\\' {
				currentHunk.Lines = append(currentHunk.Lines, v4aHunkLine{Prefix: " ", Content: line})
			}
		}
	}
	flush()

	var parseErrors []string
	for _, op := range operations {
		if op.FilePath == "" {
			parseErrors = append(parseErrors, "Operation with empty file path")
		}
		if op.Operation == v4aUpdate && len(op.Hunks) == 0 {
			parseErrors = append(parseErrors, fmt.Sprintf("UPDATE %q: no hunks found", op.FilePath))
		}
		if op.Operation == v4aMove && op.NewPath == "" {
			parseErrors = append(parseErrors, fmt.Sprintf("MOVE %q: missing destination path (expected 'src -> dst')", op.FilePath))
		}
	}
	if len(parseErrors) > 0 {
		return nil, "Parse error: " + strings.Join(parseErrors, "; ")
	}
	return operations, ""
}

func splitV4AHunk(h v4aHunk) (searchLines, replaceLines []string) {
	for _, l := range h.Lines {
		if l.Prefix != "+" {
			searchLines = append(searchLines, l.Content)
		}
		if l.Prefix != "-" {
			replaceLines = append(replaceLines, l.Content)
		}
	}
	return searchLines, replaceLines
}

func v4aResolvePath(raw string, env Env) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return p
	}
	if strings.HasPrefix(p, "~") {
		home := env.Home
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if p == "~" {
			p = home
		} else if strings.HasPrefix(p, "~/") {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) && env.Cwd != "" {
		p = filepath.Join(env.Cwd, p)
	}
	return filepath.Clean(p)
}

// applyV4APatch applies parsed V4A ops against the local filesystem (Env.Cwd).
func applyV4APatch(ops []v4aOp, env Env) map[string]any {
	if errs := validateV4AOps(ops, env); len(errs) > 0 {
		bullets := make([]string, len(errs))
		for i, e := range errs {
			bullets[i] = "  • " + e
		}
		return map[string]any{
			"success": false,
			"error":   "Patch validation failed (no files were modified):\n" + strings.Join(bullets, "\n"),
		}
	}
	files := map[string][]string{"created": {}, "deleted": {}, "modified": {}}
	var diffs []string
	var notes []string
	var applyErrs []string
	for _, op := range ops {
		switch op.Operation {
		case v4aAdd:
			ok, payload, note := applyV4AAdd(op, env)
			if !ok {
				applyErrs = append(applyErrs, "Failed to add "+op.FilePath+": "+payload)
				continue
			}
			files["created"] = append(files["created"], op.FilePath)
			diffs = append(diffs, payload)
			if note != "" {
				notes = append(notes, note)
			}
		case v4aDelete:
			ok, payload := applyV4ADelete(op, env)
			if !ok {
				applyErrs = append(applyErrs, "Failed to delete "+op.FilePath+": "+payload)
				continue
			}
			files["deleted"] = append(files["deleted"], op.FilePath)
			diffs = append(diffs, payload)
		case v4aMove:
			ok, payload := applyV4AMove(op, env)
			if !ok {
				applyErrs = append(applyErrs, "Failed to move "+op.FilePath+": "+payload)
				continue
			}
			files["modified"] = append(files["modified"], op.FilePath+" -> "+op.NewPath)
			diffs = append(diffs, payload)
		case v4aUpdate:
			ok, payload, note := applyV4AUpdate(op, env)
			if !ok {
				applyErrs = append(applyErrs, "Failed to update "+op.FilePath+": "+payload)
				continue
			}
			files["modified"] = append(files["modified"], op.FilePath)
			diffs = append(diffs, payload)
			if note != "" {
				notes = append(notes, note)
			}
		}
	}
	if len(applyErrs) > 0 {
		bullets := make([]string, len(applyErrs))
		for i, e := range applyErrs {
			bullets[i] = "  • " + e
		}
		return map[string]any{
			"success": false,
			"error":   "Apply phase failed (state may be inconsistent — run `git diff` to assess):\n" + strings.Join(bullets, "\n"),
		}
	}
	out := map[string]any{
		"success":        true,
		"diff":           strings.Join(diffs, "\n"),
		"files_modified": files["modified"],
		"files_created":  files["created"],
		"files_deleted":  files["deleted"],
	}
	if len(notes) > 0 {
		// unique preserve order
		seen := map[string]bool{}
		var uniq []string
		for _, n := range notes {
			if n != "" && !seen[n] {
				seen[n] = true
				uniq = append(uniq, n)
			}
		}
		if len(uniq) > 0 {
			out["note"] = strings.Join(uniq, "\n")
		}
	}
	return out
}

func validateV4AOps(ops []v4aOp, env Env) []string {
	var errs []string
	pending := map[string]string{} // overlay content by resolved path
	removed := map[string]bool{}
	for _, op := range ops {
		path := v4aResolvePath(op.FilePath, env)
		switch op.Operation {
		case v4aAdd:
			if removed[path] {
				delete(removed, path)
				pending[path] = v4aAddContent(op)
				continue
			}
			if _, ok := pending[path]; ok {
				errs = append(errs, op.FilePath+": file already exists — use Update File, not Add File")
				continue
			}
			if _, err := os.Stat(path); err == nil {
				errs = append(errs, op.FilePath+": file already exists — use Update File, not Add File")
				continue
			}
			pending[path] = v4aAddContent(op)
		case v4aDelete:
			if removed[path] {
				errs = append(errs, "Cannot delete "+op.FilePath+": file not found")
				continue
			}
			if _, ok := pending[path]; ok {
				delete(pending, path)
				removed[path] = true
				continue
			}
			if _, err := os.Stat(path); err != nil {
				errs = append(errs, "Cannot delete "+op.FilePath+": file not found")
				continue
			}
			removed[path] = true
		case v4aMove:
			dst := v4aResolvePath(op.NewPath, env)
			if _, err := os.Stat(path); err != nil && !removed[path] {
				if _, ok := pending[path]; !ok {
					errs = append(errs, "Cannot move "+op.FilePath+": file not found")
					continue
				}
			}
			if _, err := os.Stat(dst); err == nil && !removed[dst] {
				errs = append(errs, op.NewPath+": destination already exists — move would overwrite")
				continue
			}
			if content, ok := pending[path]; ok {
				delete(pending, path)
				pending[dst] = content
			} else {
				data, err := os.ReadFile(path)
				if err == nil {
					pending[dst] = string(data)
				}
			}
			removed[path] = true
			delete(removed, dst)
		case v4aUpdate:
			content, errMsg := v4aReadOverlay(path, pending, removed)
			if errMsg != "" {
				errs = append(errs, "Cannot read file: "+errMsg)
				continue
			}
			newContent, verr := simulateV4AUpdate(content, op)
			if verr != "" {
				errs = append(errs, verr)
				continue
			}
			pending[path] = newContent
			delete(removed, path)
		}
	}
	return errs
}

func v4aAddContent(op v4aOp) string {
	var lines []string
	for _, h := range op.Hunks {
		for _, l := range h.Lines {
			if l.Prefix == "+" {
				lines = append(lines, l.Content)
			}
		}
	}
	return strings.Join(lines, "\n")
}

func v4aReadOverlay(path string, pending map[string]string, removed map[string]bool) (string, string) {
	if removed[path] {
		return "", "file not found"
	}
	if c, ok := pending[path]; ok {
		return c, ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err.Error()
	}
	content := string(data)
	if strings.HasPrefix(content, "\ufeff") {
		content = strings.TrimPrefix(content, "\ufeff")
	}
	return content, ""
}

func simulateV4AUpdate(content string, op v4aOp) (string, string) {
	newContent := content
	for _, hunk := range op.Hunks {
		searchLines, replaceLines := splitV4AHunk(hunk)
		if len(searchLines) > 0 && strings.Join(searchLines, "\n") == strings.Join(replaceLines, "\n") {
			continue
		}
		searchPattern := strings.Join(searchLines, "\n")
		replacement := strings.Join(replaceLines, "\n")
		if len(searchLines) == 0 {
			nc, err := insertAdditionOnly(newContent, hunk, replacement)
			if err != "" {
				return "", err
			}
			newContent = nc
			continue
		}
		fres, _ := fuzzyFindAndReplaceNotes(newContent, searchPattern, replacement, false)
		if fres.Error != "" || fres.Count == 0 {
			if hunk.ContextHint != "" {
				hintPos := strings.Index(newContent, hunk.ContextHint)
				if hintPos >= 0 {
					ws := maxIntTools(0, hintPos-500)
					we := minIntTools(len(newContent), hintPos+2000)
					windowNew, _ := fuzzyFindAndReplaceNotes(newContent[ws:we], searchPattern, replacement, false)
					if windowNew.Count > 0 {
						newContent = newContent[:ws] + windowNew.Content + newContent[we:]
						continue
					}
				}
			}
			if isAlreadyApplied(newContent, searchPattern, replacement) {
				continue
			}
			msg := fres.Error
			if msg == "" {
				msg = "Could not find match"
			}
			return "", "Could not apply hunk: " + msg + formatNoMatchHint(msg, fres.Count, searchPattern, newContent)
		}
		newContent = fres.Content
	}
	return newContent, ""
}

func insertAdditionOnly(content string, hunk v4aHunk, insertText string) (string, string) {
	if hunk.ContextHint != "" {
		n := strings.Count(content, hunk.ContextHint)
		// overlapping-safe count like official
		n = countOverlapping(content, hunk.ContextHint)
		if n > 1 {
			return "", fmt.Sprintf("Addition-only hunk: context hint '%s' is ambiguous (%d occurrences) — provide a more unique hint", hunk.ContextHint, n)
		}
		if n == 1 {
			pos := strings.Index(content, hunk.ContextHint)
			eol := strings.Index(content[pos:], "\n")
			if eol < 0 {
				return content + "\n" + insertText, ""
			}
			at := pos + eol + 1
			return content[:at] + insertText + "\n" + content[at:], ""
		}
	}
	return strings.TrimRight(content, "\n") + "\n" + insertText + "\n", ""
}

func countOverlapping(text, pattern string) int {
	if pattern == "" {
		return 0
	}
	n := 0
	for i := 0; i+len(pattern) <= len(text); i++ {
		if strings.HasPrefix(text[i:], pattern) {
			n++
		}
	}
	return n
}

func applyV4AAdd(op v4aOp, env Env) (bool, string, string) {
	path := v4aResolvePath(op.FilePath, env)
	if _, err := os.Stat(path); err == nil {
		return false, op.FilePath + ": file already exists — use Update File, not Add File", ""
	}
	content := v4aAddContent(op)
	g, errMsg := runWriteGuards(op.FilePath, content, env, true)
	if errMsg != "" {
		return false, errMsg, ""
	}
	if _, err := atomicWriteFile(g.Expanded, []byte(content)); err != nil {
		return false, err.Error(), ""
	}
	diff := "--- /dev/null\n+++ b/" + op.FilePath + "\n"
	for _, line := range strings.Split(content, "\n") {
		diff += "+" + line + "\n"
	}
	return true, strings.TrimSuffix(diff, "\n"), ""
}

func applyV4ADelete(op v4aOp, env Env) (bool, string) {
	path := v4aResolvePath(op.FilePath, env)
	data, err := os.ReadFile(path)
	if err != nil {
		return false, "Cannot delete " + op.FilePath + ": file not found"
	}
	if err := os.Remove(path); err != nil {
		return false, err.Error()
	}
	return true, unifiedDiff(string(data), "", path)
}

func applyV4AMove(op v4aOp, env Env) (bool, string) {
	src := v4aResolvePath(op.FilePath, env)
	dst := v4aResolvePath(op.NewPath, env)
	if _, err := os.Stat(dst); err == nil {
		return false, op.NewPath + ": destination already exists — move would overwrite"
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return false, err.Error()
	}
	if err := os.Rename(src, dst); err != nil {
		return false, err.Error()
	}
	return true, "# Moved: " + op.FilePath + " -> " + op.NewPath
}

func applyV4AUpdate(op v4aOp, env Env) (bool, string, string) {
	path := v4aResolvePath(op.FilePath, env)
	data, err := os.ReadFile(path)
	if err != nil {
		return false, "Cannot read file: " + err.Error(), ""
	}
	content := string(data)
	if strings.HasPrefix(content, "\ufeff") {
		content = strings.TrimPrefix(content, "\ufeff")
	}
	newContent, verr := simulateV4AUpdate(content, op)
	if verr != "" {
		return false, verr, ""
	}
	g, errMsg := runWriteGuards(op.FilePath, newContent, env, true)
	if errMsg != "" {
		return false, errMsg, ""
	}
	if _, err := atomicWriteFile(g.Expanded, []byte(newContent)); err != nil {
		return false, err.Error(), ""
	}
	return true, unifiedDiff(content, newContent, path), ""
}

func maxIntTools(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minIntTools(a, b int) int {
	if a < b {
		return a
	}
	return b
}
