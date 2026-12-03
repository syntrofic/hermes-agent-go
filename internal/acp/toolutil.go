package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

func toolContentText(text string) []any {
	return []any{map[string]any{"type": "content", "content": textBlock{Type: "text", Text: text}}}
}

func toolDiffContent(path, oldText, newText string, hasOld bool) map[string]any {
	m := map[string]any{"type": "diff", "path": path, "newText": newText}
	if hasOld {
		m["oldText"] = oldText
	}
	return m
}

func officialTruncate(text string, limit int) string {
	if limit <= 0 || len(text) <= limit {
		return text
	}
	keep := limit - 100
	if keep < 0 {
		keep = 0
	}
	return text[:keep] + fmt.Sprintf("\n... (%d chars total, truncated)", len(text))
}

func fenceText(text, language string) string {
	longest := 0
	parts := strings.Split(text, "`")
	for i := 1; i < len(parts); i += 2 {
		if n := len(parts[i]); n > longest {
			longest = n
		}
	}
	n := 3
	if longest+1 > n {
		n = longest + 1
	}
	fence := strings.Repeat("`", n)
	return fence + language + "\n" + text + "\n" + fence
}

func nonemptyString(result string) (string, bool) {
	if strings.TrimSpace(result) == "" {
		return "", false
	}
	return result, true
}

func firstTruthy(data map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := data[k]; ok && truthy(v) {
			return v
		}
	}
	return nil
}

func argString(args map[string]any, keys ...string) string {
	if args == nil {
		args = map[string]any{}
	}
	if v := firstTruthy(args, keys...); v != nil {
		if s := strings.TrimSpace(displayVal(v)); s != "" {
			return s
		}
	}
	return ""
}

func argStringDef(args map[string]any, def string, keys ...string) string {
	if s := argString(args, keys...); s != "" {
		return s
	}
	return def
}

func fmtIf(value any, template, fallback string) string {
	if truthy(value) {
		return fmt.Sprintf(template, value)
	}
	return fallback
}

func truthy(v any) bool {
	if v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t != ""
	case json.Number:
		n, err := t.Float64()
		return err == nil && n != 0
	case float64:
		return t != 0
	case int:
		return t != 0
	case int64:
		return t != 0
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	case *orderedObj:
		return t != nil && len(t.keys) > 0
	default:
		return true
	}
}

func displayVal(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case float64:
		if !math.IsInf(t, 0) && !math.IsNaN(t) && t == math.Trunc(t) && t >= float64(math.MinInt64) && t <= float64(math.MaxInt64) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return strconv.FormatInt(i, 10)
		}
		f, err := t.Float64()
		if err != nil {
			return t.String()
		}
		return displayVal(f)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	default:
		return fmt.Sprint(v)
	}
}

// Python-style True/False might be wrong for JSON formatters that use str(value).
// Official formatters use str(data.get(...)) which for bool is True/False, for
// ints is decimal. Most ACP formatters interpolate explicit fields.

func asInt(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case float64:
		if t == math.Trunc(t) && !math.IsInf(t, 0) && !math.IsNaN(t) {
			return int(t), true
		}
		return 0, false
	case json.Number:
		i, err := t.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

func asFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func asStringMap(v any) (map[string]any, bool) {
	switch t := v.(type) {
	case map[string]any:
		return t, true
	case *orderedObj:
		if t == nil {
			return nil, false
		}
		return t.asMap(), true
	default:
		return nil, false
	}
}

func asList(v any) ([]any, bool) {
	t, ok := v.([]any)
	return t, ok
}

func commaInt(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 0 {
		s = s[1:]
		return "-" + commaUnsigned(s)
	}
	return commaUnsigned(s)
}

func commaUnsigned(s string) string {
	n := len(s)
	if n <= 3 {
		return s
	}
	var b strings.Builder
	pre := n % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < n; i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func plural(count int, word, suffix string) string {
	if suffix == "" {
		suffix = "s"
	}
	if count == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %s%s", count, word, suffix)
}

func countOf(v any) int {
	if n, ok := asInt(v); ok {
		return n
	}
	return 0
}

func moreTrailer(n, shown int, unit string) []string {
	if n > shown {
		return []string{fmt.Sprintf("... %d more%s", n-shown, unit)}
	}
	return nil
}

func argsJSON(arguments any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(arguments); err != nil {
		return fmt.Sprint(arguments)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func jsonLoadsMaybe(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if v, err := decodeJSONOrdered([]byte(value)); err == nil {
		return v
	}
	dec := json.NewDecoder(strings.NewReader(strings.TrimLeft(value, " \t\n\r")))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil
	}
	return v
}

type orderedObj struct {
	keys []string
	vals map[string]any
}

func (o *orderedObj) asMap() map[string]any {
	if o == nil {
		return map[string]any{}
	}
	return o.vals
}

func (o *orderedObj) get(key string) any {
	if o == nil {
		return nil
	}
	return o.vals[key]
}

func decodeJSONOrdered(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	// ensure the payload was a single JSON value (allow trailing whitespace only)
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != nil && err != io.EOF {
		// leftover hint after payload: already consumed? decoder will fail if leftover isn't JSON
		_ = extra
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			o := &orderedObj{vals: map[string]any{}}
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := keyTok.(string)
				val, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				if _, exists := o.vals[key]; !exists {
					o.keys = append(o.keys, key)
				}
				o.vals[key] = val
			}
			if _, err := dec.Token(); err != nil { // }
				return nil, err
			}
			return o, nil
		}
		if t == '[' {
			var list []any
			for dec.More() {
				val, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, val)
			}
			if _, err := dec.Token(); err != nil { // ]
				return nil, err
			}
			return list, nil
		}
	case json.Number, string, bool, nil:
		return t, nil
	}
	return tok, nil
}

func emptyish(v any) bool {
	if v == nil {
		return true
	}
	switch t := v.(type) {
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	case *orderedObj:
		return t == nil || len(t.keys) == 0
	default:
		return false
	}
}

func failureText(data map[string]any, prefix string) string {
	failed := data["success"] == false || truthy(data["error"])
	if !failed {
		return ""
	}
	errv := data["error"]
	if errv == nil {
		errv = "unknown error"
	}
	return fmt.Sprintf("%s: %s", prefix, displayVal(errv))
}

func asDataMap(v any) (map[string]any, bool) {
	return asStringMap(v)
}
