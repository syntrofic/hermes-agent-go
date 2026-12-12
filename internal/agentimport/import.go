// Package agentimport implements the native command handlers for the pinned
// agent-importers catalog entry f814c83d070944b376f16b20379867d64cef3d4b.
package agentimport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"github.com/syntrofic/hermes-agent-go/internal/backup"
	"gopkg.in/yaml.v3"
)

type Options struct {
	Preset, WorkspaceTarget, SkillConflict                                                 string
	NoBackup                                                                               bool
	Agent, Source, Home, UserHome, Display                                                 string
	Yes, DryRun, Overwrite, FromSetup, Interactive, Sync, ActivateRoutines, MigrateSecrets bool
	Bots                                                                                   []string
	In                                                                                     io.Reader
	Out                                                                                    io.Writer
}

type item struct{ Kind, Destination, Status, Reason string }
type report struct {
	Jobs    []jobReceipt
	Items   []item
	Secrets []string
	Counts  map[string]int
}
type importer struct {
	Options
	report
	execute bool
	managed map[string]string
}

type obj = map[string]any

func sub(m obj, key string) obj { v, _ := m[key].(obj); return v }
func child(m obj, key string) obj {
	if v := sub(m, key); v != nil {
		return v
	}
	v := obj{}
	m[key] = v
	return v
}
func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
func str(v any) string { s, _ := v.(string); return s }
func texts(v any) []string {
	var out []string
	if arr, ok := v.([]any); ok {
		for _, x := range arr {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
func regular(path string) bool { st, e := os.Lstat(path); return e == nil && st.Mode().IsRegular() }
func dir(path string) bool     { st, e := os.Lstat(path); return e == nil && st.IsDir() }
func read(path string) ([]byte, error) {
	st, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	b, e := os.ReadFile(path)
	return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), e
}
func target(root, rel string) (string, error) {
	rel = filepath.ToSlash(rel)
	if !fs.ValidPath(rel) || rel == "." || strings.ContainsAny(rel, "\x00\\:") {
		return "", errors.New("invalid import path")
	}
	p := root
	for _, part := range strings.Split(rel, "/") {
		p = filepath.Join(p, part)
		st, e := os.Lstat(p)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if !st.Mode().IsRegular() && !st.IsDir() {
			return "", errors.New("unsafe import destination")
		}
	}
	return p, nil
}

func write(root, rel string, data []byte) error {
	p, err := target(root, rel)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".import-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if st, e := os.Lstat(p); e == nil && st.Mode().IsRegular() {
		err = f.Chmod(st.Mode().Perm())
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), p)
}

func (a *importer) record(kind, dest, status, reason string) {
	if a.Counts == nil {
		a.Counts = map[string]int{}
	}
	a.Counts[status]++
	a.Items = append(a.Items, item{kind, dest, status, reason})
}
func (a *importer) apply(kind, dest string, action func() error) {
	if a.execute {
		if err := action(); err != nil {
			a.record(kind, dest, "error", err.Error())
			return
		}
	}
	a.record(kind, dest, "imported", "")
}
func (a *importer) skip(kind, why string) { a.record(kind, "", "skipped", why) }

var defaultDir = map[string]string{"claude-code": ".claude", "codex": ".codex", "cursor": ".cursor"}

const delimiter = "\n\u00a7\n"

var (
	frontmatter = regexp.MustCompile("(?s)\\A---[ \\t]*\\r?\\n.*?\\r?\\n---[ \\t]*(?:\\r?\\n|\\z)")
	heading     = regexp.MustCompile(`^(#{1,6})\s+(.*\S)\s*$`)
	bullet      = regexp.MustCompile(`^\s*(?:[-*]|\d+\.)\s+(.*\S)\s*$`)
	contextName = regexp.MustCompile(`(?i)\b(MEMORY|USER|SOUL|AGENTS|TOOLS|IDENTITY|CLAUDE)\.md\b`)
	secretKey   = regexp.MustCompile(`(?i)(?:^|_)(?:API[_-]?KEY|APIKEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIALS?|AUTH|PRIVATE[_-]?KEY|ACCESS[_-]?KEY)(?:_|$)|KEY$`)
	bashRule    = regexp.MustCompile(`^Bash\((.*)\)$`)
)

func normalize(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func entries(text string) []string {
	var out, headings, paragraph []string
	seen := map[string]bool{}
	emit := func(s string) {
		var parts []string
		for _, h := range headings {
			if h != "" && !contextName.MatchString(h) {
				parts = append(parts, h)
			}
		}
		if len(parts) > 0 {
			s = strings.Join(parts, " > ") + ": " + s
		}
		key := normalize(s)
		if key != "" && !seen[key] {
			out = append(out, strings.TrimSpace(s))
			seen[key] = true
		}
	}
	flush := func() {
		if len(paragraph) != 0 {
			emit(strings.Join(paragraph, " "))
			paragraph = nil
		}
	}
	code := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "\x60\x60\x60") {
			code = !code
			flush()
			continue
		}
		if code {
			continue
		}
		if m := heading.FindStringSubmatch(s); m != nil {
			flush()
			headings = append(headings[:min(len(headings), len(m[1])-1)], strings.TrimSpace(m[2]))
			continue
		}
		if m := bullet.FindStringSubmatch(s); m != nil {
			flush()
			emit(strings.TrimSpace(m[1]))
			continue
		}
		if s == "" || strings.HasPrefix(s, "|") && strings.HasSuffix(s, "|") {
			flush()
			continue
		}
		paragraph = append(paragraph, s)
	}
	flush()
	return out
}

func mergeEntries(current, incoming []string, limit int) ([]string, int) {
	seen := map[string]bool{}
	for _, e := range current {
		seen[normalize(e)] = true
	}
	size := utf8.RuneCountInString(strings.Join(current, delimiter))
	overflow := 0
	for _, entry := range incoming {
		key := normalize(entry)
		if key == "" || seen[key] {
			continue
		}
		n := size + utf8.RuneCountInString(entry)
		if len(current) > 0 {
			n += utf8.RuneCountInString(delimiter)
		}
		if n > limit {
			overflow++
			continue
		}
		current = append(current, entry)
		seen[key] = true
		size = n
	}
	return current, overflow
}

func configMap(home string) (obj, error) {
	b, err := read(filepath.Join(home, "config.yaml"))
	if os.IsNotExist(err) {
		return obj{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m obj
	if err = yaml.Unmarshal(b, &m); err != nil {
		return nil, errors.New("Could not read config.yaml safely; fix its YAML before importing")
	}
	if m == nil {
		m = obj{}
	}
	return m, nil
}

func budget(home, name string) int {
	key, limit := "memory_char_limit", 2200
	if name == "USER.md" {
		key, limit = "user_char_limit", 1375
	}
	cfg, _ := configMap(home)
	if n, err := strconv.Atoi(fmt.Sprint(sub(cfg, "memory")[key])); err == nil {
		return n
	}
	return limit
}
func grouped(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
func (a *importer) mergeMemory(kind, name string, incoming []string) {
	rel := filepath.Join("memories", name)
	p, err := target(a.Home, rel)
	if err != nil {
		a.record(kind, "", "error", err.Error())
		return
	}
	raw, err := read(p)
	if err != nil && !os.IsNotExist(err) {
		a.record(kind, p, "error", err.Error())
		return
	}
	var existing []string
	for _, e := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), delimiter) {
		if s := strings.TrimSpace(e); s != "" {
			existing = append(existing, s)
		}
	}
	limit := budget(a.Home, name)
	merged, overflow := mergeEntries(existing, incoming, limit)
	if overflow > 0 {
		a.skip(kind, fmt.Sprintf("%d entry(ies) did not fit %s's %s-char budget; raise it in config.yaml memory: or trim the store", overflow, name, grouped(limit)))
	}
	if len(merged) == len(existing) {
		a.skip(kind, "No new entries to import")
		return
	}
	a.apply(kind, p, func() error {
		if regular(p) {
			bak := fmt.Sprintf("%s.bak.%d", p, time.Now().Unix())
			f, e := os.OpenFile(bak, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if os.IsExist(e) {
				f, e = os.CreateTemp(filepath.Dir(p), filepath.Base(bak)+".*")
			}
			if e != nil {
				return fmt.Errorf("Could not back up existing memory file: %w", e)
			}
			_, e = f.Write(raw)
			if e == nil {
				e = f.Sync()
			}
			if err := f.Close(); e == nil {
				e = err
			}
			if e != nil {
				return fmt.Errorf("Could not back up existing memory file: %w", e)
			}
		}
		return write(a.Home, rel, []byte(strings.Join(merged, delimiter)+"\n"))
	})
}

func markdownFiles(root string, recursive bool) []string {
	var files []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() && !recursive && p != root {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && (filepath.Ext(p) == ".md" || recursive && filepath.Ext(p) == ".mdc") {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	return files
}

func (a *importer) markdown(kind, name string) {
	p := filepath.Join(a.Source, name)
	if _, err := target(a.Source, name); err != nil {
		a.record(kind, "", "error", err.Error())
		return
	}
	single := strings.HasSuffix(name, ".md")
	files := []string{p}
	if single {
		if !regular(p) {
			a.skip(kind, "No "+name+" found")
			return
		}
	} else {
		if !dir(p) {
			a.skip(kind, "No "+name+" directory found")
			return
		}
		files = markdownFiles(p, kind == "rules")
	}
	var incoming []string
	for _, f := range files {
		raw, e := read(f)
		if e != nil {
			a.record(kind, "", "error", "Could not read file: "+e.Error())
			if single {
				return
			}
			continue
		}
		if kind == "rules" {
			raw = frontmatter.ReplaceAll(raw, nil)
		}
		incoming = append(incoming, entries(string(raw))...)
	}
	if len(incoming) == 0 {
		a.skip(kind, "No importable entries found")
		return
	}
	a.mergeMemory(kind, "MEMORY.md", incoming)
}

func (a *importer) mapping(kind, file string, missing bool) obj {
	p := filepath.Join(a.Source, file)
	b, err := read(p)
	if os.IsNotExist(err) {
		if missing {
			a.skip(kind, "No "+filepath.Base(file)+" found")
		}
		return nil
	}
	var data any
	if err == nil {
		if strings.HasSuffix(file, ".toml") {
			err = toml.Unmarshal(b, &data)
		} else {
			err = json.Unmarshal(b, &data)
		}
	}
	if err != nil {
		a.record(kind, "", "error", "Could not parse "+filepath.Base(file)+": "+err.Error())
		return nil
	}
	m, ok := data.(obj)
	if !ok && file == "settings.json" {
		a.record(kind, "", "error", "settings.json is not a JSON object")
	}
	return m
}

func (a *importer) configure(kind string, build func(obj) bool) {
	cfg, err := configMap(a.Home)
	if err != nil {
		a.record(kind, "", "error", err.Error())
		return
	}
	if !build(cfg) || !a.execute {
		return
	}
	previous, _ := read(filepath.Join(a.Home, "config.yaml"))
	raw, err := backup.RenderConfigDocument(previous, cfg)
	if err == nil {
		err = write(a.Home, "config.yaml", raw)
	}
	if err != nil {
		a.record(kind, "", "error", err.Error())
	}
}

func (a *importer) permissions(settings obj, key string) {
	kind := "command-" + key + "list"
	rules, _ := sub(settings, "permissions")[key].([]any)
	if len(rules) == 0 {
		a.skip(kind, "No permissions."+key+" rules found")
		return
	}
	patterns := map[string]bool{}
	for _, rule := range rules {
		if m := bashRule.FindStringSubmatch(strings.TrimSpace(str(rule))); m != nil {
			p := strings.TrimSpace(m[1])
			if p == "" {
				continue
			}
			if strings.HasSuffix(p, ":*") {
				p = strings.TrimSuffix(p, ":*") + "*"
			}
			patterns[p] = true
		}
	}
	if len(patterns) == 0 {
		a.skip(kind, "No Bash(...) "+key+" rules to import")
		return
	}
	a.configure(kind, func(cfg obj) bool {
		m, k := cfg, "command_allowlist"
		if key == "deny" {
			m, k = child(cfg, "approvals"), "deny"
		}
		current := texts(m[k])
		for _, p := range current {
			patterns[p] = true
		}
		if len(patterns) == len(current) {
			a.skip(kind, "All patterns already present")
			return false
		}
		m[k] = keys(patterns)
		a.record(kind, filepath.Join(a.Home, "config.yaml"), "imported", "")
		return true
	})
}

func (a *importer) servers(servers obj) {
	kind := "mcp-servers"
	if len(servers) == 0 {
		a.skip(kind, "No MCP servers found")
		return
	}
	a.configure(kind, func(cfg obj) bool {
		existing := child(cfg, "mcp_servers")
		changed := false
		for _, name := range keys(servers) {
			srv, ok := servers[name].(obj)
			if !ok {
				a.skip(kind, "Server entry is not a mapping")
				continue
			}
			if _, present := existing[name]; present && !a.Overwrite {
				a.record(kind, "", "conflict", "MCP server already exists in Hermes config")
				continue
			}
			result := obj{}
			for _, key := range []string{"command", "url"} {
				if str(srv[key]) == "" {
					continue
				}
				result[key] = srv[key]
				field := "headers"
				if key == "command" {
					field = "env"
					if args, ok := srv["args"].([]any); ok && len(args) > 0 {
						result["args"] = args
					}
					if str(srv["cwd"]) != "" {
						result["cwd"] = srv["cwd"]
					}
				}
				for k, v := range sub(srv, field) {
					if secretKey.MatchString(k) || field == "headers" && strings.Contains(strings.ToLower(k), "authorization") {
						a.Secrets = append(a.Secrets, "mcp_servers."+name+"."+field+"."+k)
						continue
					}
					child(result, field)[k] = v
				}
			}
			if len(result) == 0 {
				a.skip(kind, "Server has neither a command nor a url")
				continue
			}
			existing[name] = result
			changed = true
			a.record(kind, "config.yaml mcp_servers."+name, "imported", "")
		}
		return changed
	})
}

func (a *importer) run() report {
	switch a.Agent {
	case "claude-code":
		settings := a.mapping("settings", "settings.json", true)
		a.markdown("claude-md", "CLAUDE.md")
		a.permissions(settings, "allow")
		a.permissions(settings, "deny")
		main := a.mapping("mcp-servers", "../.claude.json", false)
		servers := obj{}
		for _, m := range []obj{settings, main} {
			for k, v := range sub(m, "mcpServers") {
				servers[k] = v
			}
		}
		a.servers(servers)
		a.skills()
		if len(markdownFiles(filepath.Join(a.Source, "commands"), false)) > 0 {
			a.skip("slash-commands", "Claude slash commands have no direct Hermes equivalent — consider converting them into skills")
		}
	case "codex":
		cfg := a.mapping("config", "config.toml", true)
		a.markdown("agents-md", "AGENTS.md")
		a.servers(sub(cfg, "mcp_servers"))
		a.markdown("memories", "memories")
		a.skills()
	case "cursor":
		a.markdown("agents-md", "AGENTS.md")
		a.markdown("rules", "rules")
		a.servers(sub(a.mapping("mcp-servers", "mcp.json", false), "mcpServers"))
		a.skills()
	}
	sort.Strings(a.Secrets)
	a.Secrets = slices.Compact(a.Secrets)
	return a.report
}
