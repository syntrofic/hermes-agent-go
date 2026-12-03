package store

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"path/filepath"
	"strings"
	"time"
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

// SafeSessionFilename is safe_session_filename.
func SafeSessionFilename(session map[string]any, fmtName string) string {
	title := "session"
	if t, _ := session["title"].(string); t != "" {
		title = t
	}
	var b strings.Builder
	for _, r := range title {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(strings.ToLower(b.String()), ".-_")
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
	sec := int64(ts)
	nsec := int64((ts - float64(sec)) * 1e9)
	t := time.Unix(sec, nsec).UTC()
	if t.Nanosecond() == 0 {
		return t.Format("2006-01-02T15:04:05Z")
	}
	return t.Format("2006-01-02T15:04:05.000000Z")
}

func frontmatterLine(key string, value any) string {
	var shown string
	switch value.(type) {
	case nil:
		shown = "null"
	case bool:
		if value.(bool) {
			shown = "true"
		} else {
			shown = "false"
		}
	default:
		// json.dumps for int/float/list as-is, else str then dumps
		var enc any
		switch value.(type) {
		case int, int64, float64, []any:
			enc = value
		default:
			enc = stringify(value)
		}
		b, _ := json.Marshal(enc)
		// json.Marshal has no spaces; official json.dumps has no spaces for scalars either.
		shown = string(b)
	}
	return key + ": " + shown
}

func jsonBlock(value any) string {
	b, _ := json.MarshalIndent(value, "", "  ")
	// Official ensure_ascii=False; Marshal escapes non-ASCII as \uXXXX. Use pyval if needed.
	return "```json\n" + string(b) + "\n```"
}

func messageHeading(message map[string]any) string {
	role, _ := message["role"].(string)
	if role == "" {
		role = "message"
	}
	var name any
	if message["name"] != nil {
		name = message["name"]
	} else {
		name = message["tool_name"]
	}
	label := strings.ToUpper(role[:1]) + role[1:]
	if role == "tool" && name != nil && stringify(name) != "" {
		label = "Tool — " + stringify(name)
	}
	ts := isoTimestamp(firstNonNil(message["created_at"], message["timestamp"]))
	if ts != "" {
		return "### " + label + " — " + ts
	}
	return "### " + label
}

func firstNonNil(vals ...any) any {
	for _, v := range vals {
		if v != nil {
			return v
		}
	}
	return nil
}

func segments(session map[string]any) []map[string]any {
	raw, ok := session["segments"]
	if ok {
		if list, ok := raw.([]any); ok && len(list) > 0 {
			var out []map[string]any
			for _, item := range list {
				if m, ok := item.(map[string]any); ok {
					out = append(out, m)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	return []map[string]any{session}
}

func messageCount(session map[string]any) int {
	n := 0
	for _, seg := range segments(session) {
		n += len(messagesOf(seg))
	}
	return n
}

func messagesOf(session map[string]any) []map[string]any {
	raw, ok := session["messages"]
	if !ok || raw == nil {
		return nil
	}
	switch list := raw.(type) {
	case []any:
		var out []map[string]any
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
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
		for _, message := range messagesOf(segment) {
			parts = append(parts, messageHeading(message)+"\n")
			content := message["content"]
			rendered := ""
			if content != nil {
				if s, ok := content.(string); ok {
					rendered = strings.TrimRight(s, " \t\n\r")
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
		{"created_at", isoTimestamp(firstNonNil(session["started_at"], session["created_at"]))},
		{"updated_at", isoTimestamp(firstNonNil(session["last_active"], session["updated_at"]))},
		{"ended_at", isoTimestamp(session["ended_at"])},
		{"model", session["model"]},
		{"provider", firstNonNil(session["billing_provider"], session["provider"])},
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
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(outputDir, SafeSessionFilename(session, fmtName))
	if !force {
		if _, err := os.Stat(path); err == nil {
			return "", &os.PathError{Op: "create", Path: path, Err: os.ErrExist}
		}
	}
	text, err := RenderSessionMarkdown(session, fmtName, exportedAt)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// AppendManifestEntry writes one official manifest.jsonl row (keys sorted).
func AppendManifestEntry(outputDir string, session map[string]any, path, fmtName string, exportedAt float64) error {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return err
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return err
	}
	sid := sessionID(session)
	lineage := session["lineage_session_ids"]
	if lineage == nil {
		lineage = []any{sid}
	}
	ids := lineage
	if ids == nil {
		ids = []any{sid}
	}
	m := pyval.NewMap()
	// sort_keys=True official order
	m.Set("exported_at", exportedAt)
	m.Set("format", fmtName)
	m.Set("lineage_session_ids", ids)
	m.Set("message_count", int64(messageCount(session)))
	m.Set("path", path)
	m.Set("session_id", sid)
	m.Set("sha256", sum)
	line := pyval.JSONDumps(m) + "\n"
	f, err := os.OpenFile(filepath.Join(outputDir, "manifest.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line)
	return err
}

func fileSHA256(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%x", sum), nil
}
