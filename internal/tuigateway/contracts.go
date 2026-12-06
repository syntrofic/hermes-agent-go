package tuigateway

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Official contracts.registry.validate_params: every method with a declared
// params contract rejects UNKNOWN keys with 4000 before its handler runs.
// contracts/params.json is dumped from v0.23.6 by scripts/dump_tui_contracts.py.

//go:embed contracts/params.json
var paramsJSON []byte

type shape struct {
	Ref   string   `json:"ref,omitempty"`
	List  *shape   `json:"list,omitempty"`
	Dict  *shape   `json:"dict,omitempty"`
	Union []*shape `json:"union,omitempty"`
}

type modelDef struct {
	Extra  string
	Fields []fieldDef
}

type fieldDef struct {
	Name  string
	Shape *shape
}

func (m *modelDef) UnmarshalJSON(b []byte) error {
	var raw struct {
		Extra  string              `json:"extra"`
		Fields [][]json.RawMessage `json:"fields"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	m.Extra = raw.Extra
	for _, f := range raw.Fields {
		if len(f) != 2 {
			return fmt.Errorf("bad field entry")
		}
		var fd fieldDef
		if err := json.Unmarshal(f[0], &fd.Name); err != nil {
			return err
		}
		if !bytes.Equal(bytes.TrimSpace(f[1]), []byte("null")) {
			fd.Shape = &shape{}
			if err := json.Unmarshal(f[1], fd.Shape); err != nil {
				return err
			}
		}
		m.Fields = append(m.Fields, fd)
	}
	return nil
}

type contractTable struct {
	Methods map[string]shape    `json:"methods"`
	Defs    map[string]modelDef `json:"defs"`
}

var contracts = func() contractTable {
	var t contractTable
	if err := json.Unmarshal(paramsJSON, &t); err != nil {
		panic("tuigateway: contracts/params.json: " + err.Error())
	}
	return t
}()

// HasContract reports whether official v0.23.6 declares a params contract for method.
func HasContract(method string) bool {
	_, ok := contracts.Methods[method]
	return ok
}

// ContractMethods lists every official contract method name, sorted.
func ContractMethods() []string {
	out := make([]string, 0, len(contracts.Methods))
	for k := range contracts.Methods {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ordered is a JSON value that keeps object key order (pydantic reports the
// first extra key in input order).
type ordered struct {
	keys []string
	obj  map[string]*ordered
	arr  []*ordered
	kind byte // 'o' object, 'a' array, 's' scalar/null
}

func parseOrdered(b []byte) (*ordered, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return readOrdered(dec)
}

func readOrdered(dec *json.Decoder) (*ordered, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		o := &ordered{kind: 'o', obj: map[string]*ordered{}}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k := kt.(string)
			v, err := readOrdered(dec)
			if err != nil {
				return nil, err
			}
			if _, dup := o.obj[k]; !dup {
				o.keys = append(o.keys, k)
			}
			o.obj[k] = v
		}
		_, err = dec.Token()
		return o, err
	case json.Delim('['):
		o := &ordered{kind: 'a'}
		for dec.More() {
			v, err := readOrdered(dec)
			if err != nil {
				return nil, err
			}
			o.arr = append(o.arr, v)
		}
		_, err = dec.Token()
		return o, err
	default:
		return &ordered{kind: 's'}, nil
	}
}

// orderedFromAny builds an ordered view of an already-decoded value (object
// keys sorted: the caller lost the wire order).
func orderedFromAny(v any) *ordered {
	switch x := v.(type) {
	case map[string]any:
		o := &ordered{kind: 'o', obj: map[string]*ordered{}}
		for k := range x {
			o.keys = append(o.keys, k)
		}
		sort.Strings(o.keys)
		for _, k := range o.keys {
			o.obj[k] = orderedFromAny(x[k])
		}
		return o
	case []any:
		o := &ordered{kind: 'a'}
		for _, e := range x {
			o.arr = append(o.arr, orderedFromAny(e))
		}
		return o
	default:
		return &ordered{kind: 's'}
	}
}

// contractProblem returns the official 4000 message for the first unknown key
// in params, or "" when the params pass (or method has no contract).
func contractProblem(method string, params *ordered) string {
	top, ok := contracts.Methods[method]
	if !ok || params == nil {
		return ""
	}
	if loc := firstExtra(&top, params, nil); loc != nil {
		l := strings.Join(loc, ".")
		if l == "" {
			l = "params"
		}
		return invalidParamsMessage(method, l, "Extra inputs are not permitted")
	}
	return ""
}

func firstExtra(s *shape, v *ordered, loc []string) []string {
	if s == nil || v == nil {
		return nil
	}
	switch {
	case s.Ref != "":
		def, ok := contracts.Defs[s.Ref]
		if !ok || v.kind != 'o' {
			return nil
		}
		known := make(map[string]struct{}, len(def.Fields))
		for _, f := range def.Fields {
			known[f.Name] = struct{}{}
			if sub, present := v.obj[f.Name]; present {
				if l := firstExtra(f.Shape, sub, append(append([]string(nil), loc...), f.Name)); l != nil {
					return l
				}
			}
		}
		if def.Extra != "forbid" {
			return nil
		}
		for _, k := range v.keys {
			if _, ok := known[k]; !ok {
				return append(append([]string(nil), loc...), k)
			}
		}
	case s.List != nil:
		if v.kind != 'a' {
			return nil
		}
		for i, e := range v.arr {
			if l := firstExtra(s.List, e, append(append([]string(nil), loc...), fmt.Sprint(i))); l != nil {
				return l
			}
		}
	case s.Dict != nil:
		if v.kind != 'o' {
			return nil
		}
		for _, k := range v.keys {
			if l := firstExtra(s.Dict, v.obj[k], append(append([]string(nil), loc...), k)); l != nil {
				return l
			}
		}
	case len(s.Union) > 0:
		// pydantic smart union: each model branch reports under its class name.
		for _, b := range s.Union {
			if b != nil && b.Ref != "" && v.kind == 'o' {
				if l := firstExtra(b, v, append(append([]string(nil), loc...), b.Ref)); l != nil {
					return l
				}
			}
		}
	}
	return nil
}
