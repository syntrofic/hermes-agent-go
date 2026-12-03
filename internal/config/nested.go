package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Location is the result of _locate_nested.
type Location struct {
	Parents []Hop
	Curr    any
	Key     any
}

type Hop struct {
	Container any
	Key       any
}

func greedyLiteralMatch(m *pyval.Map, parts []string) (string, int, bool) {
	if m == nil || len(parts) == 0 {
		return "", 0, false
	}
	for n := len(parts); n > 0; n-- {
		cand := strings.Join(parts[:n], ".")
		if _, ok := m.M[cand]; ok {
			return cand, n, true
		}
	}
	return "", 0, false
}

func phantomSibling(m *pyval.Map, part string) string {
	if m == nil {
		return ""
	}
	prefix := part + "."
	for _, k := range m.Keys {
		if strings.HasPrefix(k, prefix) {
			return k
		}
	}
	return ""
}

// Locate is _locate_nested.
func Locate(cfg any, parts []string) (*Location, bool) {
	var parents []Hop
	current := cfg
	i := 0
	for {
		remaining := parts[i:]
		var key any
		consumed := 1
		switch c := current.(type) {
		case []any:
			n, err := strconv.Atoi(remaining[0])
			if err != nil || n >= len(c) || n < -len(c) {
				return nil, false
			}
			if n < 0 {
				n += len(c)
			}
			key = n
		case *pyval.Map:
			k, n, ok := greedyLiteralMatch(c, remaining)
			if !ok {
				return nil, false
			}
			key, consumed = k, n
		default:
			return nil, false
		}
		i += consumed
		if i == len(parts) {
			return &Location{Parents: parents, Curr: current, Key: key}, true
		}
		parents = append(parents, Hop{Container: current, Key: key})
		switch c := current.(type) {
		case []any:
			current = c[key.(int)]
		case *pyval.Map:
			current = c.M[key.(string)]
		}
	}
}

func getAt(container any, key any) any {
	switch c := container.(type) {
	case []any:
		return c[key.(int)]
	case *pyval.Map:
		return c.M[key.(string)]
	}
	return nil
}

func setAt(container any, key any, value any) {
	switch c := container.(type) {
	case []any:
		c[key.(int)] = value
	case *pyval.Map:
		c.Set(key.(string), value)
	}
}

func delAt(container any, key any) {
	switch c := container.(type) {
	case *pyval.Map:
		c.Delete(key.(string))
	case []any:
		// list deletion is not used for empty-dict cleanup; leave unused
		_ = c
	}
}

func isEmptyMap(v any) bool {
	m, ok := v.(*pyval.Map)
	return ok && len(m.Keys) == 0
}

// UnsetNested is _unset_nested. True if the key existed.
func UnsetNested(cfg *pyval.Map, dotted string) bool {
	loc, ok := Locate(cfg, SplitKeyPath(dotted))
	if !ok {
		return false
	}
	delAt(loc.Curr, loc.Key)
	current := loc.Curr
	for i := len(loc.Parents) - 1; i >= 0; i-- {
		if !isEmptyMap(current) {
			break
		}
		p := loc.Parents[i]
		delAt(p.Container, p.Key)
		current = p.Container
	}
	return true
}

// SetNested is _set_nested. Returns a ValueError-equivalent error for phantom siblings.
func SetNested(cfg *pyval.Map, dotted string, value any) error {
	parts := SplitKeyPath(dotted)
	current := any(cfg)
	i := 0
	for i < len(parts) {
		remaining := parts[i:]
		atLeaf := len(remaining) == 1
		switch c := current.(type) {
		case []any:
			part := remaining[0]
			n, err := strconv.Atoi(part)
			if err != nil {
				return fmt.Errorf("Cannot navigate into list at key %q: segment %q is not a numeric index", dotted, part)
			}
			if n < 0 {
				n += len(c)
			}
			if atLeaf {
				c[n] = value
				return nil
			}
			if n < 0 || n >= len(c) {
				return fmt.Errorf("Cannot navigate into list at key %q: segment %q is not a numeric index", dotted, part)
			}
			current = c[n]
			i++
		case *pyval.Map:
			if key, consumed, ok := greedyLiteralMatch(c, remaining); ok {
				if i+consumed == len(parts) {
					c.Set(key, value)
					return nil
				}
				cur := c.M[key]
				if _, isMap := cur.(*pyval.Map); !isMap {
					if _, isList := cur.([]any); !isList {
						empty := pyval.NewMap()
						c.Set(key, empty)
						cur = empty
					}
				}
				current = cur
				i += consumed
				continue
			}
			part := remaining[0]
			if atLeaf {
				c.Set(part, value)
				return nil
			}
			if shadowed := phantomSibling(c, part); shadowed != "" {
				escaped := strings.ReplaceAll(shadowed, ".", `\.`)
				return fmt.Errorf("Refusing to create nested key %q in %q: the mapping already contains a literal key %q that contains a dot. If you meant that key, escape its dots with a backslash (e.g. %s).", part, dotted, shadowed, escaped)
			}
			next := pyval.NewMap()
			if existing, ok := c.Get(part); ok {
				nextVal := existing
				current = nextVal
			} else {
				c.Set(part, next)
				current = next
			}
			i++
		default:
			return fmt.Errorf("Cannot navigate into %T at key %q", current, dotted)
		}
	}
	return nil
}
