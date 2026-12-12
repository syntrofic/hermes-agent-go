package tuigateway

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func init() {
	Register("skills.manage", gatewaySkillsManage)
	Register("skills.reload", gatewaySkillsReload)
}

func gatewaySkillsManage(c Conn, rid any, params map[string]any) any {
	profile := strings.TrimSpace(strOrEmpty(params["profile"]))
	dir, ok := projectHome(profile)
	if !ok {
		return Err(rid, 4064, fmt.Sprintf("profile '%s' not found", profile))
	}
	action := "list"
	if value, present := params["action"]; present {
		action = strOrEmpty(value)
	}
	query := strOrEmpty(params["query"])
	switch action {
	case "list":
		opts := skills.DefaultScanOpts()
		opts.HermesHome = dir
		categories := map[string][]string{}
		for _, row := range skills.ListEntries(opts) {
			key := row.CategoryName()
			if key == "" {
				key = "general"
			}
			categories[key] = append(categories[key], row.Name)
		}
		return OK(rid, map[string]any{"skills": categories})
	case "search":
		hits := skills.UnifiedSearch(query, skills.DefaultSources(), "all", 20)
		// The v0.23.6 RPC uses SkillMeta.describe(), which is absent. Keep
		// its wire error for matching rows; browse returns the actual metadata.
		if len(hits) > 0 {
			return Err(rid, 5024, "'SkillMeta' object has no attribute 'describe'")
		}
		return OK(rid, map[string]any{"results": []any{}})
	case "browse":
		page := asInt(params["page"], 0)
		if page == 0 {
			page, _ = strconv.Atoi(query)
		}
		size := max(1, min(100, asInt(params["page_size"], 20)))
		rows := skills.UnifiedSearch("", skills.DefaultSources(), "all", 0)
		pages := max(1, (len(rows)+size-1)/size)
		page = max(1, min(pages, page))
		items := []any{}
		for _, row := range rows[(page-1)*size : min(page*size, len(rows))] {
			items = append(items, map[string]any{"name": row.Name, "description": row.Description, "source": row.Source, "trust": row.TrustLevel, "identifier": row.Identifier})
		}
		return OK(rid, map[string]any{"items": items, "page": page, "total_pages": pages, "total": len(rows)})
	case "inspect":
		_, meta, bundle, _ := skills.ResolveIdentifier(query, skills.DefaultSources())
		info := map[string]any{}
		if meta != nil {
			info = map[string]any{"name": meta.Name, "description": meta.Description, "identifier": meta.Identifier, "source": meta.Source, "tags": append([]string{}, meta.Tags...)}
			if bundle != nil {
				if text, ok := bundle.Files["SKILL.md"]; ok {
					lines := strings.Split(text, "\n")
					if len(lines) > 50 {
						text = strings.Join(lines[:50], "\n") + fmt.Sprintf("\n\n... (%d more lines)", len(lines)-50)
					}
					info["skill_md_preview"] = text
				}
			}
		}
		return OK(rid, map[string]any{"info": info})
	case "install":
		return gatewaySkillInstall(rid, dir, query)
	default:
		return Err(rid, 4017, "unknown skills action: "+action)
	}
}

var skillInstallMu sync.Mutex

func gatewaySkillInstall(rid any, dir, query string) any {
	hub := skills.HubForProfile(dir)
	var capture []string
	fail := func(message string) any {
		capture = append(capture, message)
		log := strings.TrimSpace(strings.Join(capture[max(0, len(capture)-12):], "\n"))
		lines := strings.Split(log, "\n")
		return ErrData(rid, 5031, lines[len(lines)-1], map[string]any{"installed": false, "name": query, "log": log})
	}
	success := func() any { return OK(rid, map[string]any{"installed": true, "name": query}) }
	if err := hub.Ensure(); err != nil {
		return fail(err.Error())
	}
	if builtin, err := hub.InstallBundled(query); err != nil {
		return fail("[bold red]Error:[/] " + err.Error())
	} else if builtin != nil {
		return success()
	}
	identifier, meta, bundle, source := skills.ResolveIdentifier(query, skills.DefaultSources())
	if identifier == "" {
		return fail(fmt.Sprintf("[bold red]Error:[/] Could not find '%s' in any source.", query))
	}
	capture = append(capture, "[bold]Fetching:[/] "+identifier)
	if bundle == nil {
		return fail(fmt.Sprintf("[bold red]Error:[/] Could not download '%s'.", identifier))
	}
	if bundle.Source == "url" && (bundle.Name == "" || bundle.Metadata["awaiting_name"] == true) {
		return fail(fmt.Sprintf("[bold red]Cannot install from URL:[/] %s\nRetry with an explicit name:\n  hermes skills install %s --name <your-name>", query, query))
	}
	skillInstallMu.Lock()
	defer skillInstallMu.Unlock()
	if entry, ok := hub.Lock().Get(bundle.Name); ok {
		capture = append(capture, fmt.Sprintf("[yellow]Warning:[/] '%s' is already installed at %s", bundle.Name, entry.Str("install_path")))
		return fail("Use --force to reinstall.")
	}
	stage, err := hub.QuarantineBundle(bundle)
	if err != nil {
		return fail(err.Error())
	}
	defer hub.DiscardQuarantine(stage)
	local, _ := filepath.Rel(hub.Skills, stage)
	capture = append(capture, "[dim]Quarantined to "+local+"[/]", "[bold]Running security scan...[/]")
	scanSource, trust := skills.ScanSourceForInstall(bundle, meta, identifier, source)
	result, prov := skills.ScanSkillCached(stage, scanSource, skills.SourceURLForBundle(bundle), filepath.Join(hub.Dir(), "scan-cache"), trust)
	if allowed, _ := skills.ShouldAllowInstall(result, false); allowed != 1 {
		capture = append(capture, skills.FormatScanReport(result))
		hub.AppendAuditLog("BLOCKED", bundle.Name, bundle.Source, bundle.TrustLevel, result.Verdict, fmt.Sprintf("%d_findings", len(result.Findings)))
		return fail("\n[bold red]Not installed:[/] " + skills.ScanBlockMessage(result, identifier))
	}
	category := ""
	if source != nil && source.SourceID() == "official" {
		parent := filepath.Dir(strings.TrimPrefix(bundle.Identifier, "official/"))
		if parent != "." {
			category = parent
		}
	}
	if _, err := hub.InstallFromQuarantine(stage, bundle.Name, category, bundle, result, prov); err != nil {
		return fail(err.Error())
	}
	return success()
}

type reloadScope struct{ home, cwd, platform string }

var skillSnapshots = struct {
	sync.Mutex
	data map[reloadScope]map[string]string
}{data: map[reloadScope]map[string]string{}}

func skillCommandSlug(name string) string {
	if strings.Contains(name, ":") {
		return name
	}
	var b strings.Builder
	lastHyphen := false
	for _, r := range strings.ToLower(name) {
		if r == ' ' || r == '_' || r == '-' {
			if b.Len() > 0 && !lastHyphen {
				b.WriteByte('-')
				lastHyphen = true
			}
		} else if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
			lastHyphen = false
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

func gatewaySkillsReload(c Conn, rid any, params map[string]any) any {
	sid := strOrEmpty(params["session_id"])
	dir, platform := gatewayAppSession(sid)
	if profile := strings.TrimSpace(strOrEmpty(params["profile"])); profile != "" && findLive(sid) == nil {
		var ok bool
		dir, ok = projectHome(profile)
		if !ok {
			return Err(rid, 4064, fmt.Sprintf("profile '%s' not found", profile))
		}
	}
	opts := skills.DefaultScanOpts()
	opts.HermesHome = dir
	opts.Cwd = completionCWD(params)
	opts.SessionPlatform = platform
	publishSkillScope(opts)
	key := reloadScope{dir, opts.Cwd, platform}
	skillSnapshots.Lock()
	defer skillSnapshots.Unlock()
	before := skillSnapshots.data[key]
	after := map[string]string{}
	for _, row := range skills.ListEntries(opts) {
		if name := skillCommandSlug(row.Name); name != "" {
			if _, exists := after[name]; !exists {
				after[name] = row.Description
			}
		}
	}
	skillSnapshots.data[key] = after
	added, removed := []any{}, []any{}
	unchanged := []string{}
	lines := []string{"Reloading skills..."}
	for _, name := range slices.Sorted(maps.Keys(after)) {
		if _, ok := before[name]; ok {
			unchanged = append(unchanged, name)
			continue
		}
		if len(added) == 0 {
			lines = append(lines, "Added skills:")
		}
		lines = append(lines, "  - "+name)
		added = append(added, map[string]any{"name": name, "description": after[name]})
	}
	for _, name := range slices.Sorted(maps.Keys(before)) {
		if _, ok := after[name]; ok {
			continue
		}
		if len(removed) == 0 {
			lines = append(lines, "Removed skills:")
		}
		lines = append(lines, "  - "+name)
		removed = append(removed, map[string]any{"name": name, "description": before[name]})
	}
	if len(added) == 0 && len(removed) == 0 {
		lines = append(lines, "No new skills detected.")
	}
	lines = append(lines, fmt.Sprintf("%d skill(s) available", len(after)))
	result := map[string]any{"added": added, "removed": removed, "unchanged": unchanged, "total": len(after), "commands": len(after)}
	return OK(rid, map[string]any{"output": strings.Join(lines, "\n"), "result": result})
}
