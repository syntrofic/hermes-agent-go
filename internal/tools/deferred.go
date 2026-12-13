package tools

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"

	snowball "github.com/blevesearch/snowballstem"
	"github.com/blevesearch/snowballstem/english"
)

// The oneshot tool_search description advertises seven entries omitted
// from tools[]. This is an allowlist for that exact prompt surface only.
var oneshotDeferred = []struct{ name, source string }{
	{"browser_vault", "browser"}, {"manage_connections", "connections"},
	{"cronjob_manage", "cronjob"}, {"session_search", "session_search"},
	{"process_manage", "terminal"}, {"todo_list", "todo"}, {"text_to_speech", "tts"},
}

func allowedDeferred(env Env, name string) bool {
	if env.Assembly != nil {
		for _, deferred := range env.Assembly.Deferred {
			if deferred == name {
				return true
			}
		}
		return false
	}
	if !slices.Equal(env.ValidNames, DefaultOneshotNames) {
		return false
	}
	for _, tool := range oneshotDeferred {
		if name == tool.name {
			return true
		}
	}
	return false
}

func callDeferred(name string, args map[string]any, env Env) string {
	schema, err := deferredFunction(name, env)
	if err != nil {
		return toolCallError(notDeferrableError(name, env.ValidNames))
	}
	params, _ := schema["parameters"].(map[string]any)
	fail := func(path, constraint, msg string) string {
		return officialJSON(map[string]any{"error": msg, "path": path, "constraint": constraint, "parameters": params, "hint": "Retry tool_call with 'arguments' matching the parameters schema above."})
	}
	var missing []string
	for _, key := range stringList(params["required"]) {
		if _, ok := args[key]; !ok {
			missing = append(missing, key)
		}
	}
	if len(missing) != 0 {
		return fail("arguments", "required", fmt.Sprintf("tool_call to '%s' is missing required argument(s): %s. The tool was NOT invoked.", name, strings.Join(missing, ", ")))
	}
	properties, _ := params["properties"].(map[string]any)
	for key, raw := range args {
		property, _ := properties[key].(map[string]any)
		if minimum, ok := property["minimum"].(float64); ok {
			value, ok := raw.(float64)
			if ok && value < minimum {
				path := "arguments." + key
				return fail(path, "minimum", fmt.Sprintf("tool_call to '%s' failed argument validation at %s (minimum): %g is less than the minimum of %g. The tool was NOT invoked.", name, path, value, minimum))
			}
		}
	}
	b, err := json.Marshal(args)
	if err != nil {
		return InvalidArgsJSON
	}
	return Dispatch(name, string(b), env)
}

func bridgeTerms(args map[string]any, key string) ([]string, string) {
	var raw []any
	switch v := args[key].(type) {
	case string:
		raw = []any{v}
	case []any:
		raw = v
	case []string:
		for _, item := range v {
			raw = append(raw, item)
		}
	default:
		return nil, toolCallError(key + " is required and must be an array of strings")
	}
	var terms []string
	for _, item := range raw {
		if item == nil || item == false || item == float64(0) {
			continue
		}
		s := strings.TrimSpace(fmt.Sprint(item))
		if s != "" && (key != "names" || !slices.Contains(terms, s)) {
			terms = append(terms, s)
		}
	}
	if len(terms) == 0 {
		return nil, toolCallError(key + " is required and must contain at least one non-empty string")
	}
	maximum, hint := 7, "Retry with fewer, more targeted queries."
	if key == "names" {
		maximum, hint = 10, "Retry with fewer names per call."
	}
	if len(terms) > maximum {
		return nil, toolCallError(fmt.Sprintf("too many %s: %d > max %d. %s", key, len(terms), maximum, hint))
	}
	return terms, ""
}

func describeDeferred(args map[string]any, env Env) string {
	names, err := bridgeTerms(args, "names")
	if err != "" {
		return err
	}
	tools, errors := map[string]any{}, map[string]string{}
	var missing []string
	for _, name := range names {
		if env.Assembly != nil && !containsString(env.Assembly.Visible, name) &&
			!containsString(env.Assembly.Deferred, name) && hermesCoreTools[name] {
			errors[name] = notDeferrableError(name, env.ValidNames)
			continue
		}
		if allowedDeferred(env, name) {
			if fn, e := deferredFunction(name, env); e == nil {
				tools[name] = map[string]any{"description": fn["description"], "parameters": fn["parameters"]}
				continue
			}
		}
		if hermesCoreTools[name] || containsString(env.ValidNames, name) {
			errors[name] = notDeferrableError(name, env.ValidNames)
		} else {
			missing = append(missing, name)
		}
	}
	res := map[string]any{"tools": tools}
	if len(missing) > 0 {
		res["not_found"], res["hint"] = missing, "Names in not_found are not currently available. Re-run tool_search to refresh."
	}
	if len(errors) > 0 {
		res["errors"] = errors
	}
	return officialJSON(res)
}

var searchTerm = regexp.MustCompile(`[A-Za-z0-9]+`)

func stemSearchTerms(text string) []string {
	words := searchTerm.FindAllString(text, -1)
	stemmer := snowball.NewEnv("")
	for i, word := range words {
		stemmer.SetCurrent(strings.ToLower(word))
		english.Stem(stemmer)
		words[i] = stemmer.Current()
	}
	return words
}

type searchDocument struct {
	name, source, desc string
	required           []string
	tf                 map[string]int
	size               int
}

func deferredCatalog(env Env) []searchDocument {
	var docs []searchDocument
	if env.Assembly != nil {
		for _, name := range env.Assembly.Deferred {
			fn, err := deferredFunction(name, env)
			if err != nil {
				continue
			}
			docs = append(docs, deferredSearchDocument(name, fn))
		}
		return docs
	}
	for _, entry := range oneshotDeferred {
		if !allowedDeferred(env, entry.name) {
			continue
		}
		fn, err := deferredFunction(entry.name, env)
		if err != nil {
			continue
		}
		desc, _ := fn["description"].(string)
		params, _ := fn["parameters"].(map[string]any)
		props, _ := params["properties"].(map[string]any)
		parts := strings.Split(entry.name, "_")
		if !slices.Contains(parts, entry.source) {
			parts = append(parts, entry.source)
		}
		parts = append(parts, desc)
		for name := range props {
			parts = append(parts, name)
		}
		terms := stemSearchTerms(strings.Join(parts, " "))
		freq := map[string]int{}
		for _, term := range terms {
			freq[term]++
		}
		docs = append(docs, searchDocument{entry.name, entry.source, desc, stringList(params["required"]), freq, len(terms)})
	}
	return docs
}

func deferredSearchDocument(name string, fn map[string]any) searchDocument {
	source := toolsetForDeferredTool(name)
	desc, _ := fn["description"].(string)
	params, _ := fn["parameters"].(map[string]any)
	props, _ := params["properties"].(map[string]any)
	parts := strings.Split(name, "_")
	if !slices.Contains(parts, source) {
		parts = append(parts, source)
	}
	parts = append(parts, desc)
	for property := range props {
		parts = append(parts, property)
	}
	terms := stemSearchTerms(strings.Join(parts, " "))
	freq := map[string]int{}
	for _, term := range terms {
		freq[term]++
	}
	return searchDocument{name: name, source: source, desc: desc, required: stringList(params["required"]), tf: freq, size: len(terms)}
}

func toolsetForDeferredTool(name string) string {
	switch name {
	case "process_manage":
		return "terminal"
	case "cronjob_manage":
		return "cronjob"
	case "session_search":
		return "session_search"
	case "todo_list":
		return "todo"
	case "text_to_speech":
		return "tts"
	case "manage_connections", "browser_vault":
		return "connections"
	case "desktop_project":
		return "project"
	case "annotate_preview", "close_terminal", "desktop_preview", "drive_preview", "focus_pane", "gui_tour", "react_to_message", "read_terminal", "read_window_below", "set_theme", "show_tip":
		return "desktop_ui"
	case "manage_catalog":
		return "catalog"
	case "image_generate":
		return "image_gen"
	default:
		return "builtin"
	}
}

// rankDeferred implements tools/tool_search_catalog.py: BM25 with the
// rarest-token gate, answerable-term coverage and stable exact-name rank.
func rankDeferred(docs []searchDocument, query string, limit int) []searchDocument {
	terms := stemSearchTerms(query)
	if len(terms) == 0 || len(docs) == 0 {
		return nil
	}
	df := map[string]int{}
	total := 0
	for _, doc := range docs {
		total += doc.size
		for term := range doc.tf {
			df[term]++
		}
	}
	avg := math.Max(1, float64(total)/float64(len(docs)))
	gate := terms[0]
	answerable := map[string]bool{}
	for _, term := range terms {
		if df[term] < df[gate] {
			gate = term
		}
		if df[term] > 0 {
			answerable[term] = true
		}
	}
	required := 1
	if len(answerable) >= 4 {
		required = (len(answerable) + 1) / 2
	}
	var hits []searchDocument
	scores := map[string]float64{}
	for _, doc := range docs {
		if strings.EqualFold(doc.name, strings.TrimSpace(query)) {
			hits = append(hits, doc)
			scores[doc.name] = math.Inf(1)
			continue
		}
		if doc.tf[gate] == 0 {
			continue
		}
		covered := 0
		for term := range answerable {
			if doc.tf[term] > 0 {
				covered++
			}
		}
		if covered < required {
			continue
		}
		hits = append(hits, doc)
		for _, term := range terms {
			freq := float64(doc.tf[term])
			if freq == 0 {
				continue
			}
			idf := math.Log(1 + (float64(len(docs)-df[term])+0.5)/(float64(df[term])+0.5))
			scores[doc.name] += idf * freq * 2.5 / (freq + 1.5*(0.25+0.75*float64(doc.size)/avg))
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return scores[hits[i].name] > scores[hits[j].name] })
	return hits[:min(limit, len(hits))]
}

func ToolSearch(args map[string]any, envs ...Env) string {
	queries, err := bridgeTerms(args, "queries")
	if err != "" {
		return err
	}
	limit := min(max(1, argInt(args, "limit", 5)), 25)
	env := Env{ValidNames: DefaultOneshotNames}
	if len(envs) > 0 {
		env = envs[0]
	}
	docs := deferredCatalog(env)
	tools := map[string]any{}
	var groups []map[string]any
	for _, q := range queries {
		matches := []string{}
		for _, hit := range rankDeferred(docs, q, limit) {
			matches = append(matches, hit.name)
			desc := []rune(hit.desc)
			if len(desc) > 500 {
				desc = append(desc[:500], '…')
			}
			required := append([]string{}, hit.required...)
			tools[hit.name] = map[string]any{"source": "plugin", "source_name": hit.source, "description": string(desc), "required": required}
		}
		group := map[string]any{"query": q, "matches": matches}
		if len(matches) == 0 && len(docs) > 0 {
			counts := map[string]int{}
			for _, doc := range docs {
				counts[doc.source]++
			}
			var keys []string
			for k := range counts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var sources []map[string]any
			for _, k := range keys {
				sources = append(sources, map[string]any{"name": k, "tool_count": counts[k]})
			}
			group["available_sources"] = sources
			group["hint"] = "This query returned no lexical matches, but the sources above are connected and their tools remain available. Retry tool_search with the service name plus a concrete action or object before concluding the capability is unavailable."
		}
		groups = append(groups, group)
	}
	return officialJSON(map[string]any{"queries": queries, "tools": tools, "total_available": len(docs), "results": groups})
}
