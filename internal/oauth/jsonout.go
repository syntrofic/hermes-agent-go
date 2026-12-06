package oauth

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// JSONIndent2 is json.dumps(v, indent=2, ensure_ascii=False).
func JSONIndent2(v any) string { return indentPy(v, 0) }

func indentPy(v any, depth int) string {
	pad := strings.Repeat("  ", depth+1)
	end := strings.Repeat("  ", depth)
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return "[]"
		}
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = pad + indentPy(e, depth+1)
		}
		return "[\n" + strings.Join(parts, ",\n") + "\n" + end + "]"
	case *pyval.Map:
		if len(x.Keys) == 0 {
			return "{}"
		}
		parts := make([]string, 0, len(x.Keys))
		for _, k := range x.Keys {
			parts = append(parts, pad+pyval.JSONDumps(k)+": "+indentPy(x.M[k], depth+1))
		}
		return "{\n" + strings.Join(parts, ",\n") + "\n" + end + "}"
	}
	return pyval.JSONDumps(v)
}

func utf8Valid(b []byte) bool { return utf8.Valid(b) }

func validSingleJSON(b []byte) bool {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	var x json.RawMessage
	if err := dec.Decode(&x); err != nil {
		return false
	}
	return !dec.More() && dec.InputOffset() == int64(len(b))
}
