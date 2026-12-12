package backup

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

var hostConfig = strings.Fields("model providers fallback_providers fallback auxiliary nous auth web image_gen video_gen tts stt dashboard webapp cron max_concurrent_sessions max_live_sessions")

//go:embed messaging_bots.json
var botsJSON []byte

type bot struct {
	ID, Label string
	Names     []string
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
func envName(line string) string {
	l := strings.TrimSpace(line)
	if strings.HasPrefix(l, "#") {
		return ""
	}
	key, _, ok := strings.Cut(strings.TrimPrefix(l, "export "), "=")
	if !ok {
		return ""
	}
	return strings.TrimSpace(key)
}
func hostKey(name string) bool {
	return name == "API_SERVER_KEY" || strings.HasPrefix(name, "NOUS_") || strings.HasPrefix(name, "HERMES_") || strings.HasPrefix(name, "TOOL_GATEWAY_")
}
func envLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
}
func mergeEnv(src, live string) string {
	var old, archive, order, out []string
	owned := map[string]string{}
	for _, line := range envLines(live) {
		name := envName(line)
		if !hostKey(name) {
			continue
		}
		if _, ok := owned[name]; !ok {
			order = append(order, name)
		}
		old = append(old, line)
		owned[name] = line
	}
	for _, line := range envLines(src) {
		name := envName(line)
		if hostKey(name) {
			archive = append(archive, line)
			if kept, ok := owned[name]; ok {
				out = append(out, kept)
				delete(owned, name)
			}
		} else {
			out = append(out, line)
		}
	}
	if reflect.DeepEqual(old, archive) {
		return src
	}
	for _, name := range order {
		if line, ok := owned[name]; ok {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n") + "\n"
}

type object = map[string]any

func sub(m object, k string) object { v, _ := m[k].(object); return v }
func child(m object, k string) object {
	if old := sub(m, k); old != nil {
		return old
	}
	v := object{}
	m[k] = v
	return v
}
func bom(b []byte) []byte { return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) }
func parseConfig(raw []byte, what string) (object, error) {
	var m object
	if err := yaml.Unmarshal(bom(raw), &m); err != nil {
		return nil, fmt.Errorf("%s is not a mapping", what)
	}
	if m == nil {
		m = object{}
	}
	return m, nil
}
func parseAuth(raw []byte) (object, error) {
	var m object
	raw = bom(raw)
	if len(raw) == 0 {
		return object{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !json.Valid(raw) || dec.Decode(&m) != nil || m == nil {
		return nil, errors.New("the backup's auth.json is not an auth store")
	}
	return m, nil
}

func mergeAuth(src, live []byte) ([]byte, error) {
	archive, e := parseAuth(src)
	if e != nil {
		return nil, e
	}
	host, e := parseAuth(live)
	if e != nil {
		return nil, e
	}
	for _, key := range []string{"providers", "credential_pool"} {
		delete(sub(archive, key), "nous")
		if v, ok := sub(host, key)["nous"]; ok {
			child(archive, key)["nous"] = v
		}
	}
	if archive["active_provider"] == "nous" || host["active_provider"] == "nous" {
		archive["active_provider"] = host["active_provider"]
	}
	original, _ := parseAuth(src)
	if len(src) > 0 && reflect.DeepEqual(archive, original) {
		return src, nil
	}
	return json.MarshalIndent(archive, "", "  ")
}

func truthyFlag(v any) bool {
	return in(strings.ToLower(strings.TrimSpace(fmt.Sprint(v))), "1 true yes on y")
}
func switchBotsOff(cfg object, env string) []string {
	on := map[string]bool{}
	for _, line := range envLines(env) {
		name := envName(line)
		if name == "" {
			continue
		}
		_, value, _ := strings.Cut(line, "=")
		value = strings.Trim(strings.TrimSpace(value), "\"'")
		if value != "" && (!strings.HasSuffix(name, "_ENABLED") || truthyFlag(value)) {
			on[name] = true
		}
	}
	var bots []bot
	if err := json.Unmarshal(botsJSON, &bots); err != nil {
		panic("invalid embedded messaging platform list")
	}
	gateway := sub(cfg, "gateway")
	var disabled []string
	for _, b := range bots {
		var blocks []object
		flagged, enabled := false, false
		for _, group := range []object{sub(cfg, "platforms"), cfg, gateway, sub(gateway, "platforms")} {
			m := sub(group, b.ID)
			if m == nil {
				continue
			}
			blocks = append(blocks, m)
			if v, ok := m["enabled"]; ok {
				flagged = true
				enabled = enabled || truthyFlag(v)
			}
		}
		if !flagged {
			for _, k := range b.Names {
				enabled = enabled || on[k]
			}
		}
		if enabled {
			for _, m := range blocks {
				delete(m, "enabled")
			}
			child(child(cfg, "platforms"), b.ID)["enabled"] = false
			disabled = append(disabled, b.Label)
		}
	}
	return disabled
}

// Reuse unchanged YAML nodes so user comments, order and scalar styles survive.
func RenderConfigDocument(raw []byte, merged object) ([]byte, error) {
	original, err := parseConfig(raw, "the backup's config.yaml")
	if err != nil {
		return nil, err
	}
	if len(raw) > 0 && reflect.DeepEqual(original, merged) {
		return raw, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(bom(raw), &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return yaml.Marshal(merged)
	}
	body := doc.Content[0]
	var nodes []*yaml.Node
	seen := map[string]bool{}
	for i := 0; i < len(body.Content); i += 2 {
		k, v := body.Content[i], body.Content[i+1]
		value, ok := merged[k.Value]
		if !ok {
			continue
		}
		seen[k.Value] = true
		if !reflect.DeepEqual(value, original[k.Value]) {
			replacement := new(yaml.Node)
			if err := replacement.Encode(value); err != nil {
				return nil, err
			}
			replacement.LineComment = v.LineComment
			v = replacement
		}
		nodes = append(nodes, k, v)
	}
	for _, k := range sortedKeys(merged) {
		if seen[k] {
			continue
		}
		v := new(yaml.Node)
		if err := v.Encode(merged[k]); err != nil {
			return nil, err
		}
		nodes = append(nodes, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, v)
	}
	body.Content = nodes
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	// Compare decoded YAML, so []string and []any of the same strings
	// compare equal. Falling back unnecessarily would discard comments.
	canonical, err := yaml.Marshal(merged)
	if err != nil {
		return nil, err
	}
	want, err := parseConfig(canonical, "the requested config.yaml")
	actual, e := parseConfig(b.Bytes(), "the merged config.yaml")
	if e != nil || err != nil || !reflect.DeepEqual(want, actual) {
		return canonical, nil
	}
	return b.Bytes(), nil
}

func mergeEnvBytes(src, live []byte) ([]byte, error) {
	if !utf8.Valid(src) || !utf8.Valid(live) {
		return nil, errors.New("invalid .env encoding")
	}
	merged := mergeEnv(string(bom(src)), string(live))
	if merged == string(bom(src)) {
		return src, nil
	}
	return []byte(merged), nil
}
