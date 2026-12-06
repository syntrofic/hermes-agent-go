// Package pyval models the Python values hermes config code manipulates
// (insertion-ordered dicts, lists, str/int/float/bool/None) with Python-exact
// JSON and YAML (ruamel safe-dump style) renderers.
package pyval

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Map is an insertion-ordered dict[str, Any].
type Map struct {
	Keys []string
	M    map[string]any
}

func NewMap() *Map { return &Map{M: map[string]any{}} }

func (m *Map) Set(k string, v any) {
	if _, ok := m.M[k]; !ok {
		m.Keys = append(m.Keys, k)
	}
	m.M[k] = v
}

func (m *Map) Get(k string) (any, bool) { v, ok := m.M[k]; return v, ok }

func (m *Map) Delete(k string) {
	if _, ok := m.M[k]; !ok {
		return
	}
	delete(m.M, k)
	for i, x := range m.Keys {
		if x == k {
			m.Keys = append(m.Keys[:i:i], m.Keys[i+1:]...)
			break
		}
	}
}

// Values: nil, bool, int64, *big.Int, float64, string, []any, *Map.

// FromJSON decodes JSON preserving object key order.
func FromJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeJSON(dec)
	return v, err
}

func decodeJSON(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		switch x {
		case '{':
			m := NewMap()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := decodeJSON(dec)
				if err != nil {
					return nil, err
				}
				m.Set(kt.(string), v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return m, nil
		case '[':
			out := []any{}
			for dec.More() {
				v, err := decodeJSON(dec)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return out, nil
		}
	case json.Number:
		s := x.String()
		if !strings.ContainsAny(s, ".eE") {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				return n, nil
			}
			b, _ := new(big.Int).SetString(s, 10)
			return b, nil
		}
		f, _ := strconv.ParseFloat(s, 64)
		return f, nil
	default:
		return x, nil // string, bool, nil
	}
	return nil, fmt.Errorf("pyval: bad json")
}

// ---- YAML decode (yaml.v3 Node -> values) ----

func FromYAML(data []byte) (any, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return nil, nil
	}
	return nodeValue(doc.Content[0])
}

func nodeValue(n *yaml.Node) (any, error) {
	switch n.Kind {
	case yaml.AliasNode:
		return nodeValue(n.Alias)
	case yaml.MappingNode:
		m := NewMap()
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, err := nodeValue(n.Content[i])
			if err != nil {
				return nil, err
			}
			v, err := nodeValue(n.Content[i+1])
			if err != nil {
				return nil, err
			}
			m.Set(fmt.Sprint(k), v)
		}
		return m, nil
	case yaml.SequenceNode:
		out := []any{}
		for _, c := range n.Content {
			v, err := nodeValue(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.ScalarNode:
		if isPlainUntagged(n) {
			if v, ok := resolve11(n.Value); ok {
				return v, nil
			}
			if n.ShortTag() != "!!str" && n.ShortTag() != "!!timestamp" {
				return n.Value, nil // YAML 1.2-only forms (0o10, 1e5 without dot is 1.1-valid above)
			}
		}
		switch n.ShortTag() {
		case "!!null":
			return nil, nil
		case "!!bool":
			var b bool
			n.Decode(&b)
			return b, nil
		case "!!int":
			s := strings.ReplaceAll(n.Value, "_", "")
			if i, err := strconv.ParseInt(s, 0, 64); err == nil {
				return i, nil
			}
			if b, ok := new(big.Int).SetString(s, 0); ok {
				return b, nil
			}
			return n.Value, nil
		case "!!float":
			var f float64
			n.Decode(&f)
			return f, nil
		default:
			return n.Value, nil
		}
	}
	return nil, nil
}

// ---- Python repr/json helpers ----

// FloatRepr is repr(float).
func FloatRepr(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	s := strconv.FormatFloat(f, 'r'|0, -1, 64)
	_ = s
	// shortest round-trip digits
	digits := strconv.FormatFloat(f, 'e', -1, 64) // d.ddde±XX
	mant, expS, _ := strings.Cut(digits, "e")
	exp, _ := strconv.Atoi(expS)
	neg := strings.HasPrefix(mant, "-")
	mant = strings.TrimPrefix(mant, "-")
	ds := strings.Replace(mant, ".", "", 1)
	var out string
	if exp < -4 || exp >= 16 {
		m := ds[:1]
		if len(ds) > 1 {
			m += "." + ds[1:]
		}
		sign := "+"
		if exp < 0 {
			sign = "-"
			exp = -exp
		}
		out = fmt.Sprintf("%se%s%02d", m, sign, exp)
	} else if exp >= 0 {
		if len(ds) <= exp+1 {
			out = ds + strings.Repeat("0", exp+1-len(ds)) + ".0"
		} else {
			out = ds[:exp+1] + "." + ds[exp+1:]
		}
	} else {
		out = "0." + strings.Repeat("0", -exp-1) + ds
	}
	if neg {
		out = "-" + out
	}
	return out
}

// Str is str(value) for scalars.
func Str(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		return x
	case int64:
		return strconv.FormatInt(x, 10)
	case *big.Int:
		return x.String()
	case float64:
		return FloatRepr(x)
	case *Map, []any:
		return Repr(x) // str() of a container is its repr()
	}
	return fmt.Sprint(v)
}

// JSONDumps is json.dumps(v, ensure_ascii=False).
func JSONDumps(v any) string {
	var b strings.Builder
	jsonWrite(&b, v)
	return b.String()
}

func jsonWrite(w io.StringWriter, v any) {
	switch x := v.(type) {
	case nil:
		w.WriteString("null")
	case bool:
		if x {
			w.WriteString("true")
		} else {
			w.WriteString("false")
		}
	case int64, *big.Int:
		w.WriteString(Str(x))
	case float64:
		switch {
		case math.IsInf(x, 1):
			w.WriteString("Infinity")
		case math.IsInf(x, -1):
			w.WriteString("-Infinity")
		case math.IsNaN(x):
			w.WriteString("NaN")
		default:
			w.WriteString(FloatRepr(x))
		}
	case string:
		w.WriteString(jsonString(x))
	case []any:
		w.WriteString("[")
		for i, e := range x {
			if i > 0 {
				w.WriteString(", ")
			}
			jsonWrite(w, e)
		}
		w.WriteString("]")
	case *Map:
		w.WriteString("{")
		for i, k := range x.Keys {
			if i > 0 {
				w.WriteString(", ")
			}
			w.WriteString(jsonString(k))
			w.WriteString(": ")
			jsonWrite(w, x.M[k])
		}
		w.WriteString("}")
	default:
		w.WriteString(jsonString(fmt.Sprint(v)))
	}
}

func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else if r == utf8.RuneError {
				b.WriteRune(r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Repr is Python's repr() for the subset we store in config values.
func Repr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		return pyStrRepr(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case *big.Int:
		return x.String()
	case float64:
		return FloatRepr(x)
	case *Map:
		var b strings.Builder
		b.WriteByte('{')
		for i, k := range x.Keys {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(pyStrRepr(k))
			b.WriteString(": ")
			b.WriteString(Repr(x.M[k]))
		}
		b.WriteByte('}')
		return b.String()
	case []any:
		var b strings.Builder
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(Repr(e))
		}
		b.WriteByte(']')
		return b.String()
	}
	return fmt.Sprint(v)
}

func pyStrRepr(s string) string {
	// Single-quoted Python repr for ordinary strings.
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, "\\x%02x", r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('\'')
	return b.String()
}
