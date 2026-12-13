package tools

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	noHumanWhy         = "requires approval but no interactive user or gateway is present to approve it."
	internalContentMsg = "Refusing to write internal read_file display text as file content. " +
		"Strip read_file line-number prefixes or reconstruct the intended " +
		"file contents before writing."
	readDedupStatusMessage = "File unchanged since last read. The content from " +
		"the earlier read_file result in this conversation is " +
		"still current — refer to that instead of re-reading."
)

var (
	opaqueDocExt = map[string]bool{
		".doc": true, ".docx": true, ".docm": true,
		".xls": true, ".xlsx": true, ".xlsm": true, ".xlsb": true,
		".ppt": true, ".pps": true, ".pot": true, ".pptx": true, ".pptm": true, ".ppsx": true, ".ppsm": true,
		".odt": true, ".ods": true, ".odp": true, ".rtf": true, ".epub": true,
	}
	binaryExt = map[string]bool{
		".pdf": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
		".ico": true, ".bmp": true, ".tif": true, ".tiff": true,
		".zip": true, ".gz": true, ".tgz": true, ".bz2": true, ".xz": true, ".7z": true, ".rar": true,
		".tar": true, ".exe": true, ".dll": true, ".so": true, ".dylib": true, ".bin": true,
		".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
		".mp3": true, ".mp4": true, ".mov": true, ".avi": true, ".wav": true, ".ogg": true,
		".db": true, ".sqlite": true, ".sqlite3": true, ".wasm": true, ".class": true, ".pyc": true,
	}
	lineNumPrefix = regexp.MustCompile(`^([0-9]+)\|`)
)

type writeGuardContext struct {
	Env      Env
	Raw      string
	Expanded string
	Resolved string
}

func newWriteGuardContext(raw string, env Env) writeGuardContext {
	exp := expandPath(raw, env.Cwd, env.Home)
	return writeGuardContext{Env: env, Raw: raw, Expanded: exp, Resolved: resolveExistingOrJoin(exp)}
}

func checkSensitivePath(raw, expanded, resolved string, env Env) string {
	if isNTNamespacePath(raw) {
		return ntNamespaceError(raw, "Write")
	}
	keys := []string{denyKey(resolved), denyKey(filepath.Clean(expanded))}
	for _, k := range keys {
		if sensitiveExact[k] {
			return "Refusing to write to sensitive system path: " + raw + "\n" +
				"Use the terminal tool with sudo if you need to modify system files."
		}
		for _, pre := range sensitivePrefixes {
			trim := strings.TrimSuffix(pre, "/")
			if strings.HasPrefix(k, pre) || k == trim {
				return "Refusing to write to sensitive system path: " + raw + "\n" +
					"Use the terminal tool with sudo if you need to modify system files."
			}
		}
	}
	for _, cfg := range hermesConfigPaths(env) {
		if denyKey(cfg) == denyKey(resolved) || denyKey(cfg) == denyKey(filepath.Clean(expanded)) ||
			sameExistingFile(resolved, cfg) || sameExistingFile(expanded, cfg) {
			return "Refusing to write to Hermes config file: " + raw + "\n" +
				"Agent cannot modify security-sensitive configuration. " +
				"Edit ~/.hermes/config.yaml directly or use 'hermes config' instead."
		}
	}
	return ""
}

func isSQLiteSidecar(path string) bool {
	base := filepath.Base(path)
	for _, m := range []string{"-wal", "-shm", "-journal"} {
		if strings.HasSuffix(strings.ToLower(base), m) {
			stem := base[:len(base)-len(m)]
			ext := strings.ToLower(filepath.Ext(stem))
			if ext == ".db" || ext == ".sqlite" || ext == ".sqlite3" {
				return true
			}
		}
	}
	return false
}

func checkBinaryDocumentWrite(filepathRaw, resolved string) string {
	ext := strings.ToLower(filepath.Ext(resolved))
	if opaqueDocExt[ext] {
		return "Refusing to write plain text to binary document '" + filepathRaw + "' (" + ext + "). " +
			"A text write cannot produce a valid document container and would " +
			"corrupt the file (read_file showed you EXTRACTED text, not the real " +
			"bytes). Use the microsoft-office skill or a library like " +
			"python-docx/openpyxl/python-pptx via the terminal to create or edit " +
			"this document."
	}
	if isSQLiteSidecar(resolved) {
		return "Refusing to write plain text to binary SQLite sidecar '" + filepathRaw + "' (" + ext + "). " +
			"A -wal/-shm/-journal file holds raw database pages that SQLite " +
			"reads on the next open; text there corrupts the database. Use the " +
			"sqlite3 CLI or a SQLite library via the terminal to modify the " +
			"database instead."
	}
	pdf := ext == ".pdf"
	if pdf || binaryExt[ext] {
		st, err := os.Stat(resolved)
		if err != nil {
			if os.IsNotExist(err) {
				return ""
			}
			return "Refusing to write to '" + filepathRaw + "': could not establish whether " +
				"the target file already exists where this write would execute " +
				"(the terminal environment may be starting, unreachable, or was " +
				"removed). The file was NOT modified — retry once the environment " +
				"is reachable."
		}
		if !st.Mode().IsRegular() {
			return ""
		}
		if pdf {
			return "Refusing to overwrite existing PDF '" + filepathRaw + "' with plain text. " +
				"read_file showed you EXTRACTED text, not the real bytes — writing " +
				"text back would destroy the document. Use the pdf skill or a PDF " +
				"library via the terminal to modify it. (Creating a NEW .pdf file " +
				"is allowed.)"
		}
		return "Refusing to overwrite existing binary file '" + filepathRaw + "' (" + ext + ") " +
			"with plain text — read_file showed you extracted or mojibake " +
			"text, not the real bytes, and writing text back would destroy " +
			"the file. Use a binary-aware tool via the terminal to modify it " +
			"(for SQLite databases, the sqlite3 CLI or a SQLite library). " +
			"(Creating a NEW file with this extension is allowed.)"
	}
	return ""
}

func underHermesExemptHome(resolved string, env Env) bool {
	for _, h := range hermesHomes(env) {
		if pathUnder(resolved, h) {
			return true
		}
	}
	return false
}

func protectedInstructionTarget(raw, resolved string, env Env) string {
	base := nameKey(filepath.Base(resolved))
	for _, n := range protectedInstructionNames {
		if base == nameKey(n) {
			if raw != "" {
				return raw
			}
			return resolved
		}
	}
	if underHermesExemptHome(resolved, env) {
		return ""
	}
	if nameKey(filepath.Base(filepath.Dir(resolved))) == nameKey(".hermes") {
		if raw != "" {
			return raw
		}
		return resolved
	}
	return ""
}

func checkProtectedInstructionWrite(raw, resolved string, env Env) string {
	if hit := protectedInstructionTarget(raw, resolved, env); hit != "" {
		return "BLOCKED: write to protected agent-instruction file(s) (" + hit + ") " +
			noHumanWhy + " The user has NOT consented to this write. Do NOT retry it or " +
			"attempt the same edit via another path (terminal, execute_code, " +
			"etc.)."
	}
	return ""
}

func writeApprovalKey(resolved string, env Env) string {
	key := denyKey(resolved)
	for _, home := range guardHomes(env) {
		if key == denyKey(mustReal(filepath.Join(home, ".ssh", "config"))) {
			return "ssh_config_write"
		}
		for _, name := range shellRCFiles {
			if key == denyKey(mustReal(filepath.Join(home, name))) {
				return "shell_rc_write"
			}
		}
	}
	return ""
}

func approvalWriteClass(key string) string {
	if key == "ssh_config_write" {
		return "SSH client config file(s)"
	}
	return "shell startup file(s)"
}

func checkApprovalRequiredWrite(raw, resolved string, env Env) string {
	if err := getWriteDeniedError(resolved, resolved, env); err != "" {
		return err
	}
	key := writeApprovalKey(resolved, env)
	if key == "" {
		return ""
	}
	if approvalBypassed(env) || approvedForSession(env, key) {
		return ""
	}
	display := raw
	if display == "" {
		display = resolved
	}
	if choice, answered := requestApproval(env, key, "Write to "+approvalWriteClass(key)+" ("+display+")", "The agent wants to modify a security-sensitive file. Approve only if this change is intended."); approvalGranted(choice, answered) {
		return ""
	}
	return "BLOCKED: write to " + approvalWriteClass(key) + " (" + display + ") " +
		noHumanWhy + " Do NOT retry it via another path (terminal, execute_code) " +
		"without the user's explicit consent."
}

func isInternalFileToolContent(content string) bool {
	if content == "" {
		return false
	}
	stripped := strings.TrimSpace(content)
	if stripped != "" && strings.Contains(stripped, readDedupStatusMessage) &&
		len(stripped) <= 2*len(readDedupStatusMessage) {
		return true
	}
	var nonempty []string
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(line) != "" {
			nonempty = append(nonempty, line)
		}
	}
	if len(nonempty) == 0 {
		return false
	}
	if len(nonempty) == 1 && lineNumPrefix.MatchString(nonempty[0]) {
		return false
	}
	numbered, prev, runLen, maxRun := 0, -1, 0, 0
	for _, line := range nonempty {
		m := lineNumPrefix.FindStringSubmatch(line)
		if m == nil {
			prev, runLen = -1, 0
			continue
		}
		n, _ := strconv.Atoi(m[1])
		numbered++
		if prev >= 0 && n == prev+1 {
			runLen++
		} else {
			runLen = 1
		}
		if runLen > maxRun {
			maxRun = runLen
		}
		prev = n
	}
	if numbered*5 < len(nonempty)*3 {
		return false
	}
	return maxRun >= 2 || (numbered == len(nonempty) && numbered >= 2)
}

func staleWriteRefusal(display, reason, resolved string) map[string]any {
	out := map[string]any{
		"error": "Refusing to overwrite " + display + ": " + reason + " " +
			"The file was NOT modified. Reload the current contents with read_file " +
			"(every page, for a file that needs offset/limit), merge the requested " +
			"change, then call write_file again. For small edits, prefer patch so " +
			"existing unrelated changes are preserved.",
		"stale_write_blocked": true,
		"path":                display,
	}
	if resolved != "" {
		out["resolved_path"] = resolved
	}
	return out
}

// runWriteGuards applies official prelude: sensitive → binary → protected → approval → credential → internal.
// Cross-profile warnings are deferred (official fails open).
func runWriteGuards(raw, content string, env Env, skipInternal bool) (writeGuardContext, string) {
	g := newWriteGuardContext(raw, env)
	if msg := checkSensitivePath(raw, g.Expanded, g.Resolved, env); msg != "" {
		return g, msg
	}
	if msg := checkBinaryDocumentWrite(raw, g.Resolved); msg != "" {
		return g, msg
	}
	if msg := checkProtectedInstructionWrite(raw, g.Resolved, env); msg != "" {
		return g, msg
	}
	if msg := checkApprovalRequiredWrite(raw, g.Resolved, env); msg != "" {
		return g, msg
	}
	if denied := getWriteDeniedError(g.Resolved, g.Expanded, env); denied != "" {
		return g, denied
	}
	if !skipInternal && isInternalFileToolContent(content) {
		return g, internalContentMsg
	}
	return g, ""
}
