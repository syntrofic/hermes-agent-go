package server

import (
	"context"
	"crypto/sha1"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func skillActionName(verb, key, profile string) string {
	slug := strings.Trim(catalogSlug.ReplaceAllString(strings.ToLower(key), "-"), "-")
	if len(slug) > 48 {
		slug = slug[:48]
	}
	if slug == "" {
		slug = "skill"
	}
	if profile == "" {
		profile = "current"
	}
	digest := sha1.Sum([]byte(strings.ToLower(strings.TrimSpace(profile)) + ":" + key))
	return fmt.Sprintf("skills-%s-%s-%x", verb, slug, digest[:4])
}
func (s *Server) spawnSkillAction(w http.ResponseWriter, r *http.Request, scope dashboardScope, body *pyval.Map, op string) {
	profile, _ := body.M["profile"].(string)
	if profile == "" {
		profile = r.URL.Query().Get("profile")
	}
	args := []string{"skills", op}
	if !isCurrentProfileQuery(profile) {
		args = append([]string{"-p", scope.Name}, args...)
	}
	action := "skills-update"
	if op != "update" {
		field := "name"
		if op == "install" {
			field = "identifier"
		}
		key, ok := dashboardString(w, body, field)
		if !ok {
			return
		}
		key = strings.TrimSpace(key)
		if key == "" {
			writeJSON(w, 400, map[string]string{"detail": field + " is required"})
			return
		}
		if strings.HasPrefix(key, "-") || strings.ContainsAny(key, "\x00\r\n\\") || strings.Contains("/"+key+"/", "/../") || len(key) > 4096 || strings.HasPrefix(key, "/") {
			writeJSON(w, 400, map[string]string{"detail": "Invalid skill " + field})
			return
		}
		action = skillActionName(op, key, profile)
		args = append(args, key, "--yes")
	}
	pid, err := s.gatewayActions.spawn("action-"+action, args)
	if err != nil {
		suffix := "skill"
		if op == "update" {
			suffix = "skills"
		}
		writeJSON(w, 500, map[string]string{"detail": "Failed to " + op + " " + suffix + ": " + err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "name": action, "pid": pid})
}

func installedHubIdentifiers(hub skills.ProfileHub) map[string]any {
	out := map[string]any{}
	for _, entry := range hub.Lock().ListInstalled() {
		id := entry.Str("identifier")
		if id == "" {
			continue
		}
		row := map[string]any{"name": entry.Name, "trust_level": entry.M.M["trust_level"], "scan_verdict": entry.M.M["scan_verdict"]}
		out[id] = row
		if entry.Str("source") == "clawhub" && !strings.Contains(id, "/") {
			out["clawhub/"+id] = row
		}
	}
	return out
}
func hubSkillMeta(meta skills.SkillMeta) map[string]any {
	var repo any
	if meta.Repo != "" {
		repo = meta.Repo
	}
	return map[string]any{"name": meta.Name, "identifier": meta.Identifier, "source": meta.Source, "trust_level": meta.TrustLevel, "description": meta.Description, "tags": append([]string{}, meta.Tags...), "repo": repo}
}
func (scope dashboardScope) skillSources() []skills.SkillSource {
	env := dotenv.ParseFile(filepath.Join(scope.Home, ".env"))
	lookup := func(key string) string { return env[key] }
	return []skills.SkillSource{skills.OfficialSource{}, skills.UrlSource{}, skills.GitHubSource{Getenv: lookup}}
}

func (scope dashboardScope) skillsHub(w http.ResponseWriter, r *http.Request, op string) {
	q := r.URL.Query()
	hub := skills.HubForProfile(scope.Home)
	sources := scope.skillSources()
	switch op {
	case "updates":
		out := []map[string]string{}
		for _, row := range hub.CheckWithSources("", sources) {
			if row.Status == "update_available" {
				out = append(out, map[string]string{"name": row.Name, "identifier": row.Identifier, "source": row.Source})
			}
		}
		writeJSON(w, 200, map[string]any{"updates": out})
	case "official":
		installed := installedHubIdentifiers(hub)
		out := []map[string]any{}
		for _, meta := range (skills.OfficialSource{}).Search("", 0) {
			row := hubSkillMeta(meta)
			category, _, ok := strings.Cut(strings.TrimPrefix(meta.Identifier, "official/"), "/")
			if !ok {
				category = "general"
			}
			row["category"] = category
			row["installed"] = installed[meta.Identifier] != nil
			out = append(out, row)
		}
		writeJSON(w, 200, map[string]any{"skills": out})
	case "sources":
		labels := map[string]string{"official": "Official catalog", "hermes-index": "Hermes Index", "skills-sh": "skills.sh", "well-known": "Well-Known", "url": "Direct URL", "github": "GitHub", "clawhub": "ClawHub", "lobehub": "LobeHub", "browse-sh": "browse.sh"}
		out := []map[string]any{}
		for _, src := range sources {
			id := src.SourceID()
			row := map[string]any{"id": id, "label": labels[id], "searchable": true}
			if id == "github" {
				row["rate_limited"] = false
			}
			out = append(out, row)
		}
		writeJSON(w, 200, map[string]any{"sources": out, "index_available": false, "featured": []any{}, "installed": installedHubIdentifiers(hub)})
	case "search":
		limit := 20
		if q.Has("limit") {
			n, err := strconv.Atoi(q.Get("limit"))
			if err != nil {
				writeJSON(w, 422, map[string]any{"detail": []any{map[string]any{"loc": []string{"query", "limit"}, "type": "int_parsing", "msg": "Input should be a valid integer, unable to parse string as an integer", "input": q.Get("limit")}}})
				return
			}
			limit = max(1, min(n, 50))
		}
		query := strings.TrimSpace(q.Get("q"))
		if query == "" {
			writeJSON(w, 200, map[string]any{"results": []any{}, "source_counts": map[string]int{}, "timed_out": []any{}, "installed": map[string]any{}})
			return
		}
		rows, counts, late := searchDashboardSkills(r.Context(), sources, query, q.Get("source"), limit)
		writeJSON(w, 200, map[string]any{"results": rows, "source_counts": counts, "timed_out": late, "installed": installedHubIdentifiers(hub)})
	case "preview", "scan":
		id := strings.TrimSpace(q.Get("identifier"))
		if id == "" {
			writeJSON(w, 400, map[string]string{"detail": "identifier is required"})
			return
		}
		_, meta, bundle, source := skills.ResolveIdentifier(id, sources)
		if bundle == nil && (meta == nil || op == "scan") {
			writeJSON(w, 404, map[string]string{"detail": "Skill not found: " + id})
			return
		}
		if op == "preview" {
			row := hubSkillMeta(*meta)
			files := []string{}
			md := ""
			if bundle != nil {
				for name := range bundle.Files {
					files = append(files, name)
				}
				sort.Strings(files)
				md = bundle.Files["SKILL.md"]
				if !utf8.ValidString(md) {
					md = "(binary file)"
				}
			}
			row["files"] = files
			row["skill_md"] = md
			writeJSON(w, 200, row)
			return
		}
		scanSource, trust := skills.ScanSourceForInstall(bundle, meta, id, source)
		path, err := hub.QuarantineBundle(bundle)
		if err != nil {
			writeJSON(w, 502, map[string]string{"detail": "Hub scan failed: " + err.Error()})
			return
		}
		defer hub.DiscardQuarantine(path)
		result := skills.ScanSkill(path, scanSource, trust)
		allowed, reason := skills.ShouldAllowInstall(result, false)
		policy := map[int]string{1: "allow", 0: "block", -1: "ask"}[allowed]
		counts := map[string]int{"critical": 0, "high": 0, "medium": 0, "low": 0}
		findings := []map[string]any{}
		for _, f := range result.Findings {
			if _, ok := counts[f.Severity]; ok {
				counts[f.Severity]++
			}
			findings = append(findings, map[string]any{"severity": f.Severity, "category": f.Category, "file": f.File, "line": f.Line, "description": f.Description})
		}
		writeJSON(w, 200, map[string]any{"name": result.SkillName, "identifier": id, "source": result.Source, "trust_level": result.TrustLevel, "verdict": result.Verdict, "summary": result.Summary, "policy": policy, "policy_reason": reason, "findings": findings, "severity_counts": counts, "tier1": nil})
	}
}

func searchDashboardSkills(ctx context.Context, sources []skills.SkillSource, q, filter string, limit int) ([]map[string]any, map[string]int, []string) {
	type reply struct {
		id   string
		hits []skills.SkillMeta
	}
	results := make(chan reply, len(sources))
	pending := map[string]bool{}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, source := range sources {
		id := source.SourceID()
		if filter != "" && filter != "all" && filter != id && id != "official" {
			continue
		}
		pending[id] = true
		go func() { results <- reply{id, source.Search(q, 50)} }()
	}
	counts := map[string]int{}
	late := []string{}
	rank := map[string]int{"builtin": 2, "trusted": 1}
	ordered := []string{}
	seen := map[string]skills.SkillMeta{}
	for len(pending) > 0 {
		select {
		case result := <-results:
			delete(pending, result.id)
			counts[result.id] = len(result.hits)
			for _, meta := range result.hits {
				prev, ok := seen[meta.Identifier]
				if !ok {
					ordered = append(ordered, meta.Identifier)
				}
				if !ok || rank[meta.TrustLevel] > rank[prev.TrustLevel] {
					seen[meta.Identifier] = meta
				}
			}
		case <-ctx.Done():
			for id := range pending {
				late = append(late, id)
			}
			sort.Strings(late)
			clear(pending)
		}
	}
	out := []map[string]any{}
	for _, id := range ordered {
		out = append(out, hubSkillMeta(seen[id]))
		if len(out) == limit {
			break
		}
	}
	return out, counts, late
}
