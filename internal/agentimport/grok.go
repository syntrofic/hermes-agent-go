package agentimport

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

//go:embed grok_export_prompt.txt
var exportPrompt string

var (
	grokFence    = regexp.MustCompile("(?s)\x60\x60\x60(?:json)?\\s*\\n(.*?)\\n\x60\x60\x60")
	slugRE       = regexp.MustCompile("[^a-z0-9]+")
	tokenPattern = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|xox[abprs]-[A-Za-z0-9-]{10,}|gh[pousr]_[A-Za-z0-9]{20,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})|(?i:bearer\s+[A-Za-z0-9._~+/-]{20,})`)
)

func slug(s string) string {
	key := strings.Trim(slugRE.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-"), "-")
	if key == "" {
		return "grok-bot"
	}
	return key[:min(len(key), 64)]
}
func dicts(v any) []obj {
	arr, _ := v.([]any)
	var out []obj
	for _, x := range arr {
		if m, ok := x.(obj); ok {
			out = append(out, m)
		}
	}
	return out
}

func dropCommas(text string) string {
	var b strings.Builder
	quoted, escaped := false, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quoted {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
		} else if c == '"' {
			quoted = true
		} else if c == ',' {
			j := i + 1
			for j < len(text) && strings.ContainsRune(" \t\r\n", rune(text[j])) {
				j++
			}
			if j < len(text) && (text[j] == ']' || text[j] == '}') {
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}
func parseDocument(input string, bare bool) obj {
	fixed := strings.NewReplacer("“", "\"", "”", "\"", "‘", "'", "’", "'").Replace(input)
	for _, attempt := range []string{input, dropCommas(input), dropCommas(fixed)} {
		var data any
		if json.Unmarshal([]byte(attempt), &data) != nil {
			continue
		}
		switch v := data.(type) {
		case obj:
			_, hasBots := v["bots"]
			if v["format"] == "grok-bot-export" || hasBots {
				return v
			}
			if bare && v["name"] != nil {
				for _, k := range []string{"instructions", "routines", "skills", "apps", "memories", "user_facts"} {
					if v[k] != nil {
						return obj{"bots": []any{v}}
					}
				}
			}
		case []any:
			if bare && len(v) > 0 && len(dicts(v)) == len(v) {
				return obj{"bots": v}
			}
		}
	}
	return nil
}

func scrub(value any, where string, secrets *[]string, count *int) any {
	switch v := value.(type) {
	case obj:
		for _, key := range keys(v) {
			name := key
			if where != "" {
				name = where + "." + key
			}
			if secretKey.MatchString(key) || strings.Contains(strings.ToLower(key), "password") {
				*secrets = append(*secrets, name)
			}
			v[key] = scrub(v[key], name, secrets, count)
		}
	case []any:
		for i, x := range v {
			v[i] = scrub(x, fmt.Sprintf("%s[%d]", where, i), secrets, count)
		}
	case string:
		return tokenPattern.ReplaceAllStringFunc(v, func(string) string { *count++; return "[redacted]" })
	}
	return value
}

func parseExport(s string) ([]obj, int, error) {
	blocks := grokFence.FindAllStringSubmatch(s, -1)
	var candidates []string
	for _, match := range blocks {
		candidates = append(candidates, match[1])
	}
	if len(candidates) == 0 {
		candidates = append(candidates, strings.TrimSpace(s))
		first, last := strings.IndexByte(s, '{'), strings.LastIndexByte(s, '}')
		if first >= 0 && last > first {
			candidates = append(candidates, s[first:last+1])
		}
	}
	var bots []obj
	redacted := 0
	for _, candidate := range candidates {
		doc := parseDocument(candidate, len(blocks) == 0)
		if doc == nil {
			continue
		}
		if v, ok := doc["version"]; ok && v != float64(1) {
			return nil, 0, errors.New("unsupported export version")
		}
		var secrets []string
		scrub(doc, "", &secrets, &redacted)
		if len(secrets) > 0 {
			return nil, 0, errors.New("the export carries credential-looking keys, so it was not read: " + strings.Join(secrets[:min(5, len(secrets))], ", ") + ". Ask the Bot to export again without them.")
		}
		entries, _ := doc["bots"].([]any)
		if len(entries) == 0 {
			return nil, 0, errors.New("the export has no bots")
		}
		for i, x := range entries {
			m, _ := x.(obj)
			if strings.TrimSpace(str(m["name"])) == "" {
				return nil, 0, fmt.Errorf("bots[%d] needs a name", i)
			}
			bots = append(bots, m)
		}
		if len(blocks) == 0 {
			break
		}
	}
	if len(bots) == 0 {
		if strings.Count(s, "{") > strings.Count(s, "}") {
			return nil, 0, errors.New("the export looks cut off (more { than }); ask the Bot to send the rest as another document in the same shape, or one bot per message")
		}
		return nil, 0, errors.New("no Grok Bot export found (expected a JSON document with \"format\": \"grok-bot-export\" and a \"bots\" list)")
	}
	return mergeBots(bots), redacted, nil
}
func mergeBots(bots []obj) []obj {
	var out []obj
	seen := map[string]obj{}
	for _, m := range bots {
		key := strings.ToLower(strings.TrimSpace(str(m["name"])))
		into := seen[key]
		if into == nil {
			into = obj{}
			seen[key] = into
			out = append(out, into)
		}
		for k, v := range m {
			switch k {
			case "routines", "skills", "apps", "memories", "user_facts":
				original, _ := into[k].([]any)
				items, _ := v.([]any)
				var merged []any
				values := map[string]bool{}
				for _, x := range append(original, items...) {
					raw, _ := json.Marshal(x)
					id := string(raw)
					if s, ok := x.(string); ok {
						id = strings.TrimSpace(s)
					}
					if !values[id] {
						merged = append(merged, x)
						values[id] = true
					}
				}
				into[k] = merged
			default:
				if v != nil && v != "" || into[k] == nil {
					into[k] = v
				}
			}
		}
	}
	return out
}
func (o Options) exportFiles() ([]string, error) {
	if o.Source == "-" {
		return []string{"<pasted export>"}, nil
	}
	root := o.Source
	if root == "" {
		root = filepath.Join(o.UserHome, "Downloads")
	} else {
		root, _ = filepath.Abs(root)
		if regular(root) {
			return []string{root}, nil
		}
		if !dir(root) {
			return nil, errors.New("Export file not found: " + root)
		}
	}
	var files []string
	dirs, _ := os.ReadDir(root)
	for _, d := range dirs {
		name := d.Name()
		if !d.Type().IsRegular() {
			continue
		}
		if o.Source == "" && !strings.HasPrefix(name, "grok-bot-export") {
			continue
		}
		switch filepath.Ext(name) {
		case ".json", ".txt", ".md":
		default:
			continue
		}
		p := filepath.Join(root, name)
		if raw, e := read(p); e == nil && strings.Contains(string(raw), "grok-bot-export") {
			files = append(files, p)
		}
	}
	sort.SliceStable(files, func(i, j int) bool {
		a, e := os.Stat(files[i])
		b, f := os.Stat(files[j])
		return e == nil && f == nil && a.ModTime().Before(b.ModTime())
	})
	if len(files) == 0 && o.Source != "" {
		return nil, errors.New("No Grok Bot export found in " + root)
	}
	return files, nil
}
func (o Options) printExportInstructions() {
	fmt.Fprintln(o.Out)
	o.header("Step 1 — ask each Grok Bot to export itself")
	o.info("Grok Bot keeps your routines in its cloud account and has no export button, so each Bot")
	o.info("writes its own export. Open a Bot's chat, paste the message below, and send it.")
	o.info("Do this once per Bot you want to bring over. Nothing in Grok Bot is changed.")
	path := "grok-bot-import/export-prompt.txt"
	if !o.DryRun && write(o.Home, path, []byte(exportPrompt)) == nil {
		o.info("(The same message is saved in " + filepath.Join(o.Home, path) + ")")
	}
	fmt.Fprintln(o.Out)
	fmt.Fprintln(o.Out, exportPrompt)
	o.header("Step 2 — bring the export back")
	o.info("Copy the Bot's whole reply and press Enter when asked, or save the file it attaches")
	o.info("to ~/Downloads (grok-bot-export-<bot>.json, one per Bot) and run this command again.")
	o.info("Exports in ~/Downloads named grok-bot-export*.json are found without --source; a file")
	o.info("elsewhere: hermes import-agent grok-bot --source <file>")
}

func (o Options) readExports(files []string) (botData, []string, []string) {
	var data botData
	var errors, redactions []string
	for _, p := range files {
		var raw []byte
		var e error
		if o.Source == "-" {
			if o.In == nil {
				errors = append(errors, "empty input")
				continue
			}
			raw, e = io.ReadAll(o.In)
		} else {
			raw, e = read(p)
		}
		if e != nil {
			errors = append(errors, e.Error())
			continue
		}
		bots, n, e := parseExport(string(raw))
		if e != nil {
			errors = append(errors, e.Error())
			continue
		}
		if n > 0 {
			redactions = append(redactions, fmt.Sprintf("%s: %d token-like value(s) redacted", filepath.Base(p), n))
		}
		data.bots = append(data.bots, bots...)
	}
	data.bots = mergeBots(data.bots)
	return data, errors, redactions
}
