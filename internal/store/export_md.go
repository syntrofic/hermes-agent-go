package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	exporterVersion     = "hermes sessions export (md/qmd) v1"
	shaPlaceholder      = "__SHA256_PLACEHOLDER__"
	verificationHeading = "## Export verification"
)

// RenderSessionMarkdown is hermes_cli.session_export_md.render_session_markdown.
// exportedAt is Unix seconds (time.time()); the CLI passes time.Now().
func RenderSessionMarkdown(session map[string]any, fmtName string, exportedAt float64) (string, error) {
	if fmtName != "md" && fmtName != "qmd" {
		return "", fmt.Errorf("fmt must be 'md' or 'qmd'")
	}
	body := exportBodyWithoutHash(session, fmtName, exportedAt)
	digest := strings.ReplaceAll(body, "`"+shaPlaceholder+"`", "`pending`")
	sum := sha256.Sum256([]byte(digest))
	return strings.ReplaceAll(body, shaPlaceholder, fmt.Sprintf("%x", sum)), nil
}

var invalidSlug = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// SafeSessionFilename is safe_session_filename.
func SafeSessionFilename(session map[string]any, fmtName string) string {
	title := "session"
	if t, _ := session["title"].(string); t != "" {
		title = t
	}
	slug := strings.ToLower(strings.Trim(invalidSlug.ReplaceAllString(title, "-"), ".-_"))
	if slug == "" {
		slug = "session"
	}
	if len(slug) > 60 {
		slug = slug[:60]
	}
	return sessionID(session) + "-" + slug + "." + fmtName
}

func sessionID(session map[string]any) string {
	for _, k := range []string{"id", "session_id"} {
		if v, ok := session[k]; ok && v != nil {
			s := stringify(v)
			if s != "" {
				return s
			}
		}
	}
	return "unknown-session"
}

func stringify(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	default:
		return fmt.Sprint(v)
	}
}

func isoTimestamp(value any) string {
	if value == nil {
		return ""
	}
	if s, ok := value.(string); ok && s == "" {
		return ""
	}
	ts, ok := CoerceEpoch(value)
	if !ok {
		return stringify(value)
	}
	return strings.TrimSuffix(isoUTC(ts), "+00:00") + "Z"
}

func frontmatterLine(key string, value any) string {
	switch v := value.(type) {
	case int:
		value = int64(v)
	case nil, bool, int64, float64, string, []any:
	default:
		value = stringify(v)
	}
	return key + ": " + pyval.JSONDumps(value)
}

func jsonBlock(value any) string {
	// pyval preserves nested tool argument key order. Also support callers
	// supplying plain maps decoded via encoding/json.
	var b bytes.Buffer
	var pretty bytes.Buffer
	switch v := value.(type) {
	case *pyval.Map:
		b.WriteString(pyval.JSONDumps(v))
	case []any:
		plain := false
		for _, elem := range v {
			if _, ok := elem.(map[string]any); ok {
				plain = true
				break
			}
		}
		if !plain {
			b.WriteString(pyval.JSONDumps(v))
		}
	}
	if b.Len() == 0 {
		encoder := json.NewEncoder(&b)
		encoder.SetEscapeHTML(false)
		_ = encoder.Encode(value)
	}
	_ = json.Indent(&pretty, bytes.TrimSpace(b.Bytes()), "", "  ")
	return "```json\n" + pretty.String() + "\n```"
}

func messageHeading(message map[string]any) string {
	role, _ := message["role"].(string)
	if role == "" {
		role = "message"
	}
	name := firstNonEmpty(message["name"], message["tool_name"])
	labelRunes := []rune(strings.ToLower(role))
	labelRunes[0] = unicode.ToTitle(labelRunes[0])
	label := string(labelRunes)
	if role == "tool" && name != nil && stringify(name) != "" {
		label = "Tool — " + stringify(name)
	}
	ts := isoTimestamp(firstNonEmpty(message["created_at"], message["timestamp"]))
	if ts != "" {
		return "### " + label + " — " + ts
	}
	return "### " + label
}

func firstNonEmpty(vals ...any) any {
	for i, v := range vals {
		if i == len(vals)-1 || (v != nil && v != "" && !isFalsyNumber(v)) {
			return v
		}
	}
	return nil
}

func markdownRows(value any) []map[string]any {
	list, _ := value.([]any)
	out := make([]map[string]any, 0, len(list))
	for _, elem := range list {
		switch row := elem.(type) {
		case map[string]any:
			out = append(out, row)
		case *pyval.Map:
			out = append(out, row.M)
		}
	}
	return out
}

func segments(session map[string]any) []map[string]any {
	if rows := markdownRows(session["segments"]); len(rows) != 0 {
		return rows
	}
	return []map[string]any{session}
}

func messageCount(session map[string]any) int {
	n := 0
	for _, seg := range segments(session) {
		rows, _ := seg["messages"].([]any)
		n += len(rows)
	}
	return n
}

func renderMessages(session map[string]any) string {
	segs := segments(session)
	if messageCount(session) == 0 {
		return "## Messages\n\n_No messages in this session._\n"
	}
	var parts []string
	parts = append(parts, "## Messages\n")
	for _, segment := range segs {
		if len(segs) > 1 {
			parts = append(parts, "## Compression segment: "+sessionID(segment)+"\n")
		}
		for _, message := range markdownRows(segment["messages"]) {
			parts = append(parts, messageHeading(message)+"\n")
			content := message["content"]
			rendered := ""
			if content != nil {
				if s, ok := content.(string); ok {
					rendered = strings.TrimRightFunc(s, unicode.IsSpace)
				} else {
					rendered = jsonBlock(content)
				}
			}
			if rendered != "" {
				parts = append(parts, rendered+"\n")
			}
			if tc := message["tool_calls"]; tc != nil && tc != false {
				// truthy tool_calls
				if !isEmpty(tc) {
					parts = append(parts, "\n\n## Tool calls\n\n"+jsonBlock(tc)+"\n")
				}
			}
			parts = append(parts, "")
		}
	}
	return strings.TrimRight(strings.Join(parts, "\n"), "\n") + "\n"
}

func isEmpty(v any) bool {
	if v == nil {
		return true
	}
	switch x := v.(type) {
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

func exportBodyWithoutHash(session map[string]any, fmtName string, exportedAt float64) string {
	sid := sessionID(session)
	exportedISO := isoTimestamp(exportedAt)
	mc := messageCount(session)
	archived := asBool(session["archived"])
	var toolCalls any = 0
	if v := session["tool_call_count"]; v != nil && !isFalsyNumber(v) {
		toolCalls = v
	}
	fields := [][2]any{
		{"session_id", sid},
		{"title", session["title"]},
		{"source", session["source"]},
		{"created_at", isoTimestamp(firstNonEmpty(session["started_at"], session["created_at"]))},
		{"updated_at", isoTimestamp(firstNonEmpty(session["last_active"], session["updated_at"]))},
		{"ended_at", isoTimestamp(session["ended_at"])},
		{"model", session["model"]},
		{"provider", firstNonEmpty(session["billing_provider"], session["provider"])},
		{"cwd", session["cwd"]},
		{"archived", archived},
		{"message_count", mc},
		{"tool_call_count", toolCalls},
	}
	if ids := session["lineage_session_ids"]; ids != nil && !isEmpty(ids) {
		fields = append(fields, [2]any{"lineage_session_ids", ids})
	}
	fields = append(fields, [2]any{"format", fmtName}, [2]any{"exported_at", exportedISO}, [2]any{"exporter", exporterVersion})

	var fm []string
	fm = append(fm, "---")
	for _, kv := range fields {
		fm = append(fm, frontmatterLine(kv[0].(string), kv[1]))
	}
	fm = append(fm, "---", "")

	title := sid
	if t, _ := session["title"].(string); t != "" {
		title = t
	}
	var parts []string
	parts = append(parts, strings.Join(fm, "\n"))
	parts = append(parts, "# "+title+"\n")
	parts = append(parts, "Session ID: `"+sid+"`\n")
	if src, _ := session["source"].(string); src != "" {
		parts = append(parts, "Source: `"+src+"`\n")
	}
	if cwd, _ := session["cwd"].(string); cwd != "" {
		parts = append(parts, "Working directory: `"+cwd+"`\n")
	}
	parts = append(parts, renderMessages(session))
	stored := mc
	if v, ok := session["message_count"]; ok && v != nil {
		stored = asInt(v)
	}
	parts = append(parts,
		verificationHeading+"\n",
		"- Session id: `"+sid+"`",
		fmt.Sprintf("- Exported messages: `%d`", mc),
		fmt.Sprintf("- Source DB message count at export: `%d`", stored),
		"- Exported at: `"+exportedISO+"`",
		"- SHA256 of exported body: `"+shaPlaceholder+"`",
	)
	return strings.TrimRight(strings.Join(parts, "\n"), "\n") + "\n"
}

func asBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	}
	return false
}

func asInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	return 0
}

func isFalsyNumber(v any) bool {
	switch x := v.(type) {
	case int:
		return x == 0
	case int64:
		return x == 0
	case float64:
		return x == 0
	}
	return false
}

// WriteSessionMarkdown writes the official filename into outputDir.
func WriteSessionMarkdown(session map[string]any, outputDir, fmtName string, exportedAt float64, force bool) (string, error) {
	text, err := RenderSessionMarkdown(session, fmtName, exportedAt)
	if err != nil {
		return "", err
	}
	return writeMarkdownFile(session, outputDir, fmtName, text, force)
}

func writeMarkdownFile(session map[string]any, outputDir, fmtName, text string, force bool) (string, error) {
	name := SafeSessionFilename(session, fmtName)
	if !filepath.IsLocal(name) || strings.ContainsAny(name, "/\\") {
		return "", fmt.Errorf("invalid session id for Markdown filename")
	}
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(outputDir, name)
	// --force may replace a path, never follow a symlink to another file.
	var file *os.File
	var err error
	if force {
		file, err = os.CreateTemp(outputDir, ".session-export-*")
	} else {
		file, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	}
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()
	_, err = file.WriteString(text)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil && force {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		return "", err
	}
	return path, nil
}

// AppendManifestEntry writes one official manifest.jsonl row (keys sorted).
func AppendManifestEntry(outputDir string, session map[string]any, path, fmtName string, exportedAt float64) error {
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return err
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return err
	}
	sid := sessionID(session)
	lineage := session["lineage_session_ids"]
	if isEmpty(lineage) {
		lineage = []any{sid}
	}
	m := pyval.NewMap()
	// sort_keys=True official order
	m.Set("exported_at", exportedAt)
	m.Set("format", fmtName)
	m.Set("lineage_session_ids", lineage)
	m.Set("message_count", int64(messageCount(session)))
	m.Set("path", path)
	m.Set("session_id", sid)
	m.Set("sha256", sum)
	line := pyval.JSONDumps(m) + "\n"
	f, err := os.OpenFile(filepath.Join(outputDir, "manifest.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.WriteString(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func fileSHA256(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%x", sum), nil
}
