// Package learning builds the profile's journey graph shared by CLI, slash and dashboard.
package learning

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

type Node struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Kind      string `json:"kind"`
	Source    string `json:"memorySource,omitempty"`
	Timestamp int64  `json:"timestamp"`
	Category  string `json:"category"`
	UseCount  int    `json:"useCount"`
	State     string `json:"state"`
	CreatedBy any    `json:"createdBy"`
	Pinned    bool   `json:"pinned"`
	related   []string
	words     map[string]bool
}

type Edge struct {
	Source string `json:"source"`
	Target string `json:"target"`
}
type Cluster struct {
	Category string `json:"category"`
	Count    int    `json:"count"`
}
type Card struct {
	Source      string `json:"source"`
	Timestamp   int64  `json:"timestamp"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	Fingerprint string `json:"fingerprint"`
}
type Graph struct {
	Nodes    []Node         `json:"nodes"`
	Edges    []Edge         `json:"edges"`
	Clusters []Cluster      `json:"clusters"`
	Memory   []Card         `json:"memory"`
	Stats    map[string]any `json:"stats"`
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
func fingerprint(s string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(s))))[:12]
}
func timestamp(v any) (int64, bool) {
	s := strings.TrimSpace(fmt.Sprint(v))
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return int64(f), true
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05Z07:00", time.DateTime, time.DateOnly} {
		if t, e := time.Parse(layout, s); e == nil {
			return t.Unix(), true
		}
	}
	return 0, false
}
func metadata(fm map[string]any, key string) any {
	if val := fm[key]; val != nil && val != "" {
		return val
	}
	m, _ := fm["metadata"].(map[string]any)
	h, _ := m["hermes"].(map[string]any)
	return h[key]
}
func related(fm map[string]any) []string {
	var out []string
	switch r := metadata(fm, "related_skills").(type) {
	case []any:
		for _, v := range r {
			out = append(out, fmt.Sprint(v))
		}
	case string:
		out = strings.Split(strings.Trim(r, "[]"), ",")
	}
	for i := range out {
		out[i] = strings.TrimSpace(out[i])
	}
	return out
}
func readUsage(dir string) map[string]map[string]any {
	var records map[string]map[string]any
	if data, err := os.ReadFile(filepath.Join(dir, "skills", ".usage.json")); err == nil {
		_ = json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &records)
	}
	return records
}

func learnedSkills(dir string) []Node {
	local := filepath.Join(dir, "skills")
	records := readUsage(dir)
	opts := skills.LoadOptsFromConfig(skills.ScanOpts{HermesHome: dir})
	var external []string
	for _, r := range skills.SearchRoots(opts) {
		if r.Tier == skills.TierExternal {
			external = append(external, r.Dir)
		}
	}
	seen := map[string]bool{}
	nodes := []Node{}
	for i, root := range []string{skills.BundledSkillsDir(), local} {
		for _, path := range skills.IterSkillIndexFiles(root) {
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			b, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			fm, _ := skills.ParseFrontmatter(clip(strings.TrimPrefix(string(b), "\ufeff"), 4000))
			name, _ := fm["name"].(string)
			if name == "" {
				name = filepath.Base(filepath.Dir(path))
			}
			name = strings.TrimSpace(name)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			if i == 0 {
				continue
			}
			rec := records[name]
			count, _ := strconv.Atoi(fmt.Sprint(rec["use_count"]))
			creator, _ := rec["created_by"].(string)
			if creator != "agent" && creator != "learn" && count <= 0 {
				continue
			}
			mounted := false
			for _, r := range external {
				if skills.UnderRoot(path, r) {
					mounted = true
					break
				}
			}
			if mounted {
				continue
			}
			cat, _ := metadata(fm, "category").(string)
			if cat == "" {
				cat = filepath.Base(filepath.Dir(filepath.Dir(path)))
			}
			ts := info.ModTime().Unix()
			for _, k := range []string{"last_activity_at", "last_used_at", "last_viewed_at", "last_patched_at", "created_at"} {
				if value, ok := timestamp(rec[k]); ok {
					if value != 0 {
						ts = value
					}
					break
				}
			}
			state, _ := rec["state"].(string)
			if state == "" {
				state = "active"
			}
			nodes = append(nodes, Node{ID: name, Label: name, Kind: "skill", Timestamp: ts, Category: cat, UseCount: count, State: state, CreatedBy: rec["created_by"], Pinned: rec["pinned"] == true, related: related(fm), words: words(name)})
		}
	}
	return nodes
}

var wordPattern = regexp.MustCompile(`[a-z0-9]{3,}`)

func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, word := range wordPattern.FindAllString(strings.ToLower(s), -1) {
		out[word] = true
	}
	return out
}
func matchSkills(text string, nodes []Node) []string {
	text = strings.ToLower(text)
	tokens := words(text)
	scores := map[string]int{}
	var names []string
	for _, n := range nodes {
		score := 0
		if strings.Contains(text, strings.ToLower(n.ID)) {
			score += 6
		}
		for w := range n.words {
			if tokens[w] {
				score++
			}
		}
		if score > 0 {
			names = append(names, n.ID)
			scores[n.ID] = score
		}
	}
	sort.Slice(names, func(i, j int) bool {
		if scores[names[i]] == scores[names[j]] {
			return names[i] < names[j]
		}
		return scores[names[i]] > scores[names[j]]
	})
	return names[:min(len(names), 4)]
}

func Build(dir string) Graph {
	nodes := learnedSkills(dir)
	g := Graph{Nodes: nodes, Edges: []Edge{}, Clusters: []Cluster{}, Memory: []Card{}}
	cats := map[string]int{}
	known := map[string]bool{}
	created, used := 0, 0
	for _, n := range nodes {
		known[n.ID] = true
		if cats[n.Category] == 0 {
			g.Clusters = append(g.Clusters, Cluster{Category: n.Category})
		}
		cats[n.Category]++
		if n.CreatedBy == "agent" {
			created++
		}
		if n.UseCount > 0 {
			used++
		}
	}
	linked := map[string]bool{}
	seen := map[Edge]bool{}
	for _, n := range nodes {
		for _, other := range n.related {
			if n.ID == other || !known[other] {
				continue
			}
			e := Edge{min(n.ID, other), max(n.ID, other)}
			if seen[e] {
				continue
			}
			linked[e.Source] = true
			linked[e.Target] = true
			seen[e] = true
			g.Edges = append(g.Edges, e)
		}
	}
	rank := func() {
		for i, c := range g.Clusters {
			g.Clusters[i].Count = cats[c.Category]
		}
		sort.SliceStable(g.Clusters, func(i, j int) bool { return g.Clusters[i].Count > g.Clusters[j].Count })
	}
	rank()
	top := [][2]any{}
	for _, cat := range g.Clusters[:min(8, len(g.Clusters))] {
		top = append(top, [2]any{cat.Category, cat.Count})
	}
	n, e := max(1, len(nodes)), len(g.Edges)
	for _, src := range []struct{ target, source string }{{"memory", "memory"}, {"user", "profile"}} {
		chunks, ts, _ := tools.MemoryEntries(dir, src.target)
		for i, chunk := range chunks {
			first, _, _ := strings.Cut(chunk, "\n")
			first = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(first), "# "))
			title := clip(first, 80)
			if title != first {
				title += "…"
			}
			card := Card{src.source, ts + int64(i), title, clip(chunk, 1200), fingerprint(chunk)}
			id := fmt.Sprintf("memory:%s:%d:%s", src.source, len(g.Memory), card.Fingerprint)
			g.Memory = append(g.Memory, card)
			g.Nodes = append(g.Nodes, Node{ID: id, Label: title, Kind: "memory", Source: card.Source, Timestamp: card.Timestamp, Category: "memory", State: "active", CreatedBy: "memory"})
			for _, name := range matchSkills(card.Title+"\n"+card.Body, nodes) {
				g.Edges = append(g.Edges, Edge{id, name})
			}
		}
	}
	if len(g.Memory) > 0 {
		if cats["memory"] == 0 {
			g.Clusters = append(g.Clusters, Cluster{Category: "memory"})
		}
		cats["memory"] = len(g.Memory)
		rank()
	}
	g.Stats = map[string]any{"nodes": len(nodes), "related_edges": e, "edges_per_node": math.RoundToEven(float64(e)*1000/float64(n)) / 1000, "linked_nodes": len(linked), "isolated_pct": math.RoundToEven(float64(n-len(linked))*1000/float64(n)) / 10, "categories": lenCategories(nodes), "agent_created": created, "used": used, "top_categories": top, "memory_nodes": len(g.Memory), "memory_skill_edges": len(g.Edges) - e, "learned_skills": len(nodes)}
	return g
}
func lenCategories(nodes []Node) int {
	cats := map[string]bool{}
	for _, n := range nodes {
		cats[n.Category] = true
	}
	return len(cats)
}
