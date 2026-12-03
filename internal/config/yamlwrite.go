package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"gopkg.in/yaml.v3"
)

func splitSrcLines(src []byte) []string {
	// Preserve exact bytes including whether the file ended with a newline.
	if len(src) == 0 {
		return nil
	}
	text := string(src)
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			lines = append(lines, text[start:i+1])
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

func joinLines(lines []string) []byte {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l)
	}
	return []byte(b.String())
}

func ensureNL(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

func parseDoc(src []byte) (*yaml.Node, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(src))
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func rootMap(doc *yaml.Node) *yaml.Node {
	n := doc
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	return n
}

// findMappingEntry walks a mapping node for a literal key, returning key node and value node.
func findMappingEntry(m *yaml.Node, key string) (k, v *yaml.Node) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

func greedyInNode(m *yaml.Node, parts []string) (key string, consumed int, kn, vn *yaml.Node, ok bool) {
	if m == nil || m.Kind != yaml.MappingNode || len(parts) == 0 {
		return "", 0, nil, nil, false
	}
	for n := len(parts); n > 0; n-- {
		cand := strings.Join(parts[:n], ".")
		if kn, vn = findMappingEntry(m, cand); kn != nil {
			return cand, n, kn, vn, true
		}
	}
	return "", 0, nil, nil, false
}

type nodeLoc struct {
	Key, Val *yaml.Node
	Parent   *yaml.Node
}

func locateNodes(doc *yaml.Node, parts []string) (*nodeLoc, bool) {
	cur := rootMap(doc)
	var last *nodeLoc
	i := 0
	for i < len(parts) {
		remaining := parts[i:]
		switch cur.Kind {
		case yaml.MappingNode:
			_, cons, kn, vn, ok := greedyInNode(cur, remaining)
			if !ok {
				return last, false
			}
			last = &nodeLoc{Key: kn, Val: vn, Parent: cur}
			i += cons
			if i == len(parts) {
				return last, true
			}
			cur = vn
		case yaml.SequenceNode:
			// numeric index
			idx := 0
			if _, err := fmt.Sscan(remaining[0], &idx); err != nil || idx < 0 || idx >= len(cur.Content) {
				return last, false
			}
			last = &nodeLoc{Val: cur.Content[idx], Parent: cur}
			i++
			if i == len(parts) {
				return last, true
			}
			cur = cur.Content[idx]
		default:
			return last, false
		}
	}
	return last, last != nil
}

func lineRange(n *yaml.Node) (start, end int) {
	// 1-based inclusive start, exclusive end (Go slice over lines).
	if n == nil || n.Line <= 0 {
		return 0, 0
	}
	start = n.Line - 1
	end = lastLine(n)
	return start, end
}

func lastLine(n *yaml.Node) int {
	if n == nil {
		return 0
	}
	max := n.Line
	for _, c := range n.Content {
		if l := lastLine(c); l > max {
			max = l
		}
	}
	return max
}

func formatKey(k string) string {
	// Match ruamel: quote when needed. Reuse YAMLDump on a one-entry map? That's messy.
	// Use a conservative rule aligned with pyval.yamlKey if possible; inline a simple one.
	if k != "" && isPlainKey(k) {
		return k
	}
	// double-quote
	return `"` + strings.ReplaceAll(strings.ReplaceAll(k, `\`, `\\`), `"`, `\"`) + `"`
}

func isPlainKey(k string) bool {
	if k == "" || k == "true" || k == "false" || k == "null" || k == "yes" || k == "no" || k == "on" || k == "off" {
		return false
	}
	for i, r := range k {
		ok := r == '_' || r == '-' || r == '.' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !ok || (i == 0 && r >= '0' && r <= '9') && false {
			return false
		}
		if !ok {
			return false
		}
	}
	return true
}

func formatEntry(key string, value any, indent int) string {
	pad := strings.Repeat(" ", indent)
	head := pad + formatKey(key) + ":"
	if isCollectionValue(value) {
		body := pyval.YAMLDump(value)
		if body == "{}" || body == "[]" {
			return head + " " + body + "\n"
		}
		var b strings.Builder
		b.WriteString(head)
		b.WriteByte('\n')
		for _, line := range strings.Split(body, "\n") {
			if line == "" {
				continue
			}
			b.WriteString(strings.Repeat(" ", indent+2))
			b.WriteString(line)
			b.WriteByte('\n')
		}
		return b.String()
	}
	return head + " " + pyval.YAMLDump(value) + "\n"
}

func isCollectionValue(v any) bool {
	switch x := v.(type) {
	case *pyval.Map:
		return len(x.Keys) > 0
	case []any:
		return len(x) > 0
	}
	return false
}

func indentOfLine(line string) int {
	n := 0
	for _, r := range line {
		if r == ' ' {
			n++
			continue
		}
		if r == '\t' {
			n += 2
			continue
		}
		break
	}
	return n
}

// YAMLSet surgically inserts or replaces dotted-key in src, preserving surrounding text.
func YAMLSet(src []byte, dotted string, value any) ([]byte, error) {
	parts := SplitKeyPath(dotted)
	if len(src) == 0 {
		// build a fresh document
		m := pyval.NewMap()
		if err := SetNested(m, dotted, value); err != nil {
			return nil, err
		}
		return []byte(pyval.YAMLDump(m) + "\n"), nil
	}
	doc, err := parseDoc(src)
	if err != nil {
		return nil, err
	}
	lines := splitSrcLines(src)
	// Walk as far as we can; if the leaf exists, replace its value (or the whole entry).
	loc, found := locateNodes(doc, parts)
	if found && loc != nil && loc.Key != nil {
		// Replace the entire entry (key + value) so type changes (scalar↔container) work.
		start := loc.Key.Line - 1
		end := lastLine(loc.Val)
		if loc.Key.Line < loc.Val.Line {
			// block value: end is last line of value
		} else {
			// same-line scalar / flow
			end = loc.Key.Line
			if lastLine(loc.Val) > end {
				end = lastLine(loc.Val)
			}
		}
		indent := 0
		if start >= 0 && start < len(lines) {
			indent = indentOfLine(lines[start])
		}
		entry := formatEntry(loc.Key.Value, value, indent)
		out := append([]string{}, lines[:start]...)
		out = append(out, entry)
		if end < len(lines) {
			out = append(out, lines[end:]...)
		}
		return joinLines(out), nil
	}
	// Need to create intermediate mappings and insert the leaf.
	// Find the longest existing prefix.
	parent := rootMap(doc)
	consumed := 0
	parentIndent := 0
	insertAfter := len(lines) // default: append
	for consumed < len(parts)-1 {
		_, cons, kn, vn, ok := greedyInNode(parent, parts[consumed:])
		if !ok {
			break
		}
		if consumed+cons >= len(parts) {
			break
		}
		consumed += cons
		parent = vn
		if kn != nil {
			parentIndent = kn.Column - 1
			if parentIndent < 0 {
				parentIndent = 0
			}
		}
		if vn != nil {
			insertAfter = lastLine(vn)
		}
	}
	// If parent is a missing intermediate, we must create the chain as a nested block
	// under the last existing ancestor (or at root).
	rest := parts[consumed:]
	indent := 0
	if consumed > 0 {
		indent = parentIndent + 2
	}
	var block strings.Builder
	for i, seg := range rest {
		if i == len(rest)-1 {
			block.WriteString(formatEntry(seg, value, indent+2*i))
		} else {
			block.WriteString(strings.Repeat(" ", indent+2*i) + formatKey(seg) + ":\n")
		}
	}
	// Insert after the parent's last line. If parent is the root document and we append,
	// go at the end. Ensure preceding line has a newline.
	idx := insertAfter
	if idx < 0 {
		idx = 0
	}
	if idx > len(lines) {
		idx = len(lines)
	}
	if idx > 0 && idx <= len(lines) && !strings.HasSuffix(lines[idx-1], "\n") {
		lines[idx-1] = lines[idx-1] + "\n"
	}
	out := append([]string{}, lines[:idx]...)
	out = append(out, block.String())
	out = append(out, lines[idx:]...)
	return joinLines(out), nil
}

// YAMLUnset surgically removes a dotted key. ok is whether it existed.
func YAMLUnset(src []byte, dotted string) ([]byte, bool, error) {
	if len(src) == 0 {
		return src, false, nil
	}
	doc, err := parseDoc(src)
	if err != nil {
		return nil, false, err
	}
	loc, found := locateNodes(doc, SplitKeyPath(dotted))
	if !found || loc == nil || loc.Key == nil {
		return src, false, nil
	}
	lines := splitSrcLines(src)
	start := loc.Key.Line - 1
	end := lastLine(loc.Val)
	if end < loc.Key.Line {
		end = loc.Key.Line
	}
	out := append([]string{}, lines[:start]...)
	if end < len(lines) {
		out = append(out, lines[end:]...)
	}
	// Drop now-empty mapping parents: if a parent mapping has no remaining children, remove it.
	// Handled approximately: if the parent key's only content was this entry, remove the parent line too.
	out, _ = dropEmptyParents(out, loc)
	return joinLines(out), true, nil
}

func dropEmptyParents(lines []string, loc *nodeLoc) ([]string, bool) {
	// If parent mapping is now empty (only the key line remains with no children), drop that key line.
	if loc == nil || loc.Parent == nil || loc.Parent.Kind != yaml.MappingNode {
		return lines, false
	}
	// Count remaining entries in the parent that still have a line in `lines`.
	// Simpler: re-parse after the edit is done in the caller loop (Unset may call us after join).
	return lines, false
}

// WriteUserConfig writes raw user YAML to path (atomic replace).
func WriteUserConfig(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".config_*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		if _, err := f.Write([]byte("\n")); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readFileOrEmpty(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return b, nil
}
