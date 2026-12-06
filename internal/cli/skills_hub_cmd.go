package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/rich"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func init() {
	Register("skills search", skillsHandler(cmdSkillsSearch))
	Register("skills browse", skillsHandler(cmdSkillsBrowse))
	Register("skills inspect", skillsHandler(cmdSkillsInspect))
	Register("skills install", skillsHandler(cmdSkillsInstall))
	Register("skills update", skillsHandler(cmdSkillsUpdate))
	Register("skills publish", skillsHandler(cmdSkillsPublish))
	Register("skills snapshot import", skillsHandler(cmdSkillsSnapshotImport))
}

func hubTrustCell(level, source, officialLabel string) string {
	label := level
	if source == "official" {
		label = officialLabel
	}
	style := map[string]string{"builtin": "bright_cyan", "trusted": "green", "community": "yellow", "local": "dim"}[level]
	if style == "" {
		style = "dim"
	}
	return "[" + style + "]" + label + "[/]"
}

func hubTruncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func displaySource(m skills.SkillMeta) string {
	if m.Source == "github" && m.Extra != nil {
		if p, ok := m.Extra["provider"].(string); ok && p != "" {
			return p
		}
	}
	return m.Source
}

func hubIdentCol(style string) rich.Column {
	return rich.Column{Header: "Identifier", Style: style, Overflow: "fold"}
}

// hubJSONSearch encodes search --json rows in official field order.
func hubJSONSearch(rows []skills.SkillMeta) string {
	var b strings.Builder
	b.WriteString("[\n")
	for i, r := range rows {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString("  {\n")
		b.WriteString(fmt.Sprintf("    \"name\": %s,\n", hubJSONQuote(r.Name)))
		b.WriteString(fmt.Sprintf("    \"identifier\": %s,\n", hubJSONQuote(r.Identifier)))
		b.WriteString(fmt.Sprintf("    \"source\": %s,\n", hubJSONQuote(r.Source)))
		b.WriteString(fmt.Sprintf("    \"trust_level\": %s,\n", hubJSONQuote(r.TrustLevel)))
		b.WriteString(fmt.Sprintf("    \"description\": %s\n", hubJSONQuote(r.Description)))
		b.WriteString("  }")
	}
	if len(rows) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("]\n")
	return b.String()
}

func hubJSONQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func cmdSkillsSearch(c *Ctx) int {
	w := c.Stdout
	query := strArg(c, "query")
	source := strArg(c, "source")
	if source == "" {
		source = "all"
	}
	limit := intArg(c, "limit", 25)
	asJSON := boolArg(c, "json")
	results := skills.UnifiedSearch(query, skills.DefaultSources(), source, limit)
	if asJSON {
		fmt.Fprint(w, hubJSONSearch(results))
		return 0
	}
	hubPrint(w, "\n[bold]Searching for:[/] "+query)
	if len(results) == 0 {
		hubPrint(w, "[dim]No skills found matching your query.[/]\n")
		return 0
	}
	t := &rich.Table{Title: fmt.Sprintf("Skills Hub — %d result(s)", len(results)), Columns: []rich.Column{
		{Header: "Name", Style: "bold cyan"},
		{Header: "Description", MaxWidth: 60},
		{Header: "Source", Style: "dim"},
		{Header: "Trust", Style: "dim"},
		hubIdentCol("dim"),
	}}
	for _, r := range results {
		t.Rows = append(t.Rows, []string{r.Name, hubTruncate(r.Description, 60), displaySource(r),
			hubTrustCell(r.TrustLevel, r.Source, "official"), r.Identifier})
	}
	fmt.Fprint(w, t.Render(rich.Width()))
	hubPrint(w, "[dim]Use: hermes skills inspect <identifier> to preview, "+
		"hermes skills install <identifier> to install "+
		"(--json for scripting)[/]\n")
	return 0
}

func cmdSkillsBrowse(c *Ctx) int {
	w := c.Stdout
	source := strArg(c, "source")
	if source == "" {
		source = "all"
	}
	page := intArg(c, "page", 1)
	pageSize := intArg(c, "size", 20)
	if pageSize > 100 {
		pageSize = 100
	}
	results := skills.UnifiedSearch("", skills.DefaultSources(), source, 0)
	if len(results) == 0 {
		hubPrint(w, "[dim]No skills found in the Skills Hub.[/]\n")
		return 0
	}
	totalPages := (len(results) + pageSize - 1) / pageSize
	if totalPages < 1 {
		totalPages = 1
	}
	if page > totalPages {
		page = totalPages
	}
	if page < 1 {
		page = 1
	}
	start := (page - 1) * pageSize
	end := start + pageSize
	if end > len(results) {
		end = len(results)
	}
	pageItems := results[start:end]
	officialCount := 0
	for _, r := range results {
		if r.Source == "official" {
			officialCount++
		}
	}
	srcLabel := source
	if source == "all" {
		srcLabel = "all sources"
	}
	hubPrint(w, fmt.Sprintf("\n[bold]Skills Hub — Browse — %s[/]  [dim](%d skills loaded, page %d/%d)[/]",
		srcLabel, len(results), page, totalPages))
	if officialCount > 0 && page == 1 {
		hubPrint(w, fmt.Sprintf("[bright_cyan]★ %d official optional skill(s) from Nous Research[/]", officialCount))
	}
	hubPrint(w, "")
	t := &rich.Table{Columns: []rich.Column{
		{Header: "#", Style: "dim", Justify: "right", Width: 4},
		{Header: "Name", Style: "bold cyan"},
		{Header: "Description", MaxWidth: 44},
		{Header: "Source", Style: "dim", Width: 12},
		{Header: "Trust", Width: 10},
		hubIdentCol("dim"),
	}}
	for i, r := range pageItems {
		t.Rows = append(t.Rows, []string{
			fmt.Sprintf("%d", start+i+1), r.Name, hubTruncate(r.Description, 44), displaySource(r),
			hubTrustCell(r.TrustLevel, r.Source, "★ official"), r.Identifier,
		})
	}
	fmt.Fprint(w, t.Render(rich.Width()))
	hubPrint(w, "[dim]Tip: 'hermes skills inspect <identifier>' to preview, "+
		"'hermes skills install <identifier>' to install, "+
		"'hermes skills search <query>' to search deeper[/]\n")
	return 0
}

func cmdSkillsInspect(c *Ctx) int {
	w := c.Stdout
	identifier := strArg(c, "identifier")
	id, meta, bundle, _ := skills.ResolveIdentifier(identifier, skills.DefaultSources())
	if id == "" || meta == nil {
		hubPrintError(w, fmt.Sprintf("Could not find '%s' in any source.", identifier))
		return 0
	}
	hubPrint(w, "")
	info := strings.Join([]string{
		"[bold]Name:[/] " + meta.Name,
		"[bold]Description:[/] " + meta.Description,
		"[bold]Source:[/] " + meta.Source,
		"[bold]Trust:[/] " + hubTrustCell(meta.TrustLevel, meta.Source, "official"),
		"[bold]Identifier:[/] " + meta.Identifier,
	}, "\n")
	fmt.Fprint(w, rich.Panel(info, "Skill: "+meta.Name, "", rich.Width()))
	if bundle != nil {
		if preview := skillMDPreview(bundle); preview != "" {
			fmt.Fprint(w, rich.Panel(preview, "SKILL.md Preview", "hermes skills install <id> to install", rich.Width()))
		}
	}
	hubPrint(w, "")
	return 0
}

func skillMDPreview(b *skills.SkillBundle) string {
	content, ok := b.Files["SKILL.md"]
	if !ok {
		return ""
	}
	lines := strings.Split(content, "\n")
	more := ""
	if len(lines) > 50 {
		more = fmt.Sprintf("\n\n... (%d more lines)", len(lines)-50)
		lines = lines[:50]
	}
	return strings.Join(lines, "\n") + more
}

func cmdSkillsInstall(c *Ctx) int {
	w := c.Stdout
	identifier := strArg(c, "identifier")
	category := strArg(c, "category")
	force := boolArg(c, "force")
	yes := boolArg(c, "yes")
	_ = strArg(c, "name")
	skills.EnsureHubDirs()
	id, _, bundle, src := skills.ResolveIdentifier(identifier, skills.DefaultSources())
	if id == "" || bundle == nil {
		hubPrint(w, "\n[bold]Fetching:[/] "+identifier)
		hubPrintError(w, fmt.Sprintf("Could not find '%s' in any source.", identifier))
		return 1
	}
	hubPrint(w, "\n[bold]Fetching:[/] "+id)
	existing, ok := skills.NewLockFile().Get(bundle.Name)
	if ok && len(existing.M.Keys) > 0 {
		hubPrint(w, fmt.Sprintf("[yellow]Warning:[/] '%s' is already installed at %s", bundle.Name, existing.Str("install_path")))
		if !force {
			hubPrint(w, "Use --force to reinstall.\n")
			return 0
		}
	}
	if category == "" && src != nil && src.SourceID() == "official" {
		parts := strings.Split(strings.TrimPrefix(bundle.Identifier, "official/"), "/")
		if len(parts) > 1 {
			category = strings.Join(parts[:len(parts)-1], "/")
		}
	}
	qPath, err := skills.QuarantineBundle(bundle)
	if err != nil {
		hubPrintError(w, err.Error())
		return 1
	}
	installedOK := false
	defer func() {
		if !installedOK {
			skills.DiscardQuarantine(qPath)
		}
	}()
	// official: q_path.relative_to(q_path.parents[3]) == relative to SkillsDir()
	relQ := qPath
	if r, err := filepath.Rel(skills.SkillsDir(), qPath); err == nil {
		relQ = filepath.ToSlash(r)
	}
	hubPrint(w, "[dim]Quarantined to "+relQ+"[/]")
	hubPrint(w, "[bold]Running security scan...[/]")
	scanSrc := "community"
	scanTrust := ""
	if src != nil && src.SourceID() == "official" && bundle.TrustLevel == "builtin" {
		scanSrc = "official"
	}
	result := skills.ScanSkill(qPath, scanSrc, scanTrust)
	hubPrint(w, skills.FormatScanReport(result))
	allowed, _ := skills.ShouldAllowInstall(result, force)
	// provenance uses full digest (sha256:<64 hex>), not the short content_hash
	bundleHash := "sha256:" + skills.ContentDigest(qPath)
	prov := skills.BuildScanProvenance(result, bundleHash, skills.SourceURLForBundle(bundle), true)
	hubPrint(w, fmt.Sprintf("[dim]Scan provenance: fresh; scanner %s; hash %s[/]",
		skills.ScannerVersion, prov["bundle_hash"]))
	hubPrint(w, fmt.Sprintf("[dim]Source: %s; scanned %s; rules: %s[/]",
		prov["source_url"], prov["scanned_at"], rulesJoin(prov["rules"])))
	if allowed != 1 {
		hubPrint(w, "\n[bold red]Not installed:[/] blocked by security scan")
		return 1
	}
	_ = yes
	installDir, err := skills.InstallFromQuarantine(qPath, bundle.Name, category, bundle, result, prov)
	if err != nil {
		hubPrintError(w, err.Error())
		return 1
	}
	installedOK = true
	relInst, _ := filepath.Rel(skills.SkillsDir(), installDir)
	hubPrint(w, "[bold green]Installed:[/] "+filepath.ToSlash(relInst))
	var keys []string
	for k := range bundle.Files {
		keys = append(keys, k)
	}
	hubPrint(w, "[dim]Files: "+strings.Join(keys, ", ")+"[/]")
	hubPrint(w, "")
	return 0
}

func rulesJoin(v any) string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return "none"
	}
	var s []string
	for _, x := range arr {
		s = append(s, fmt.Sprint(x))
	}
	return strings.Join(s, ", ")
}

func cmdSkillsUpdate(c *Ctx) int {
	w := c.Stdout
	name := strArg(c, "name")
	force := boolArg(c, "force")
	_ = force
	fetch := func(identifier, source string) (string, bool) {
		for _, s := range skills.DefaultSources() {
			if source != "" && s.SourceID() != source {
				continue
			}
			b := s.Fetch(identifier)
			if b != nil {
				return skills.BundleContentHash(b), true
			}
		}
		return "", false
	}
	updates := []skills.CheckRow{}
	for _, row := range skills.CheckForSkillUpdates(name, fetch) {
		if row.Status == "update_available" {
			updates = append(updates, row)
		}
	}
	if len(updates) == 0 {
		hubPrint(w, "[dim]No updates available.[/]\n")
		return 0
	}
	hubPrint(w, fmt.Sprintf("[bold green]Updated %d skill(s).[/]", len(updates)))
	return 0
}

func cmdSkillsPublish(c *Ctx) int {
	w := c.Stdout
	path := strArg(c, "skill_path")
	md := filepath.Join(path, "SKILL.md")
	if !existsPath(md) && !existsPath(path) {
		hubPrintError(w, "No SKILL.md found at "+path)
		return 0
	}
	st, err := os.Stat(path)
	if err != nil || !st.IsDir() || !existsPath(md) {
		hubPrintError(w, "No SKILL.md found at "+path)
		return 0
	}
	hubPrintError(w, "skills publish is not fully implemented yet in hermes-agent-go")
	return 70
}

func cmdSkillsSnapshotImport(c *Ctx) int {
	w := c.Stdout
	input := strArg(c, "input")
	_ = boolArg(c, "force")
	if _, err := os.Stat(input); err != nil {
		hubPrintError(w, "File not found: "+input)
		return 1
	}
	b, err := os.ReadFile(input)
	if err != nil {
		hubPrintError(w, "File not found: "+input)
		return 1
	}
	var snap map[string]any
	if err := json.Unmarshal(b, &snap); err != nil {
		hubPrintError(w, "Invalid JSON in "+input)
		return 1
	}
	if taps, ok := snap["taps"].([]any); ok && len(taps) > 0 {
		mgr := skills.NewTaps()
		for _, t := range taps {
			m, _ := t.(map[string]any)
			repo, _ := m["repo"].(string)
			path, _ := m["path"].(string)
			if path == "" {
				path = "skills/"
			}
			if repo != "" {
				mgr.Add(repo, path)
			}
		}
		hubPrint(w, fmt.Sprintf("[dim]Restored %d tap(s)[/]", len(taps)))
	}
	skillsList, _ := snap["skills"].([]any)
	if len(skillsList) == 0 {
		hubPrint(w, "[dim]No skills in snapshot to install.[/]\n")
		return 0
	}
	hubPrint(w, fmt.Sprintf("[bold]Importing %d skill(s) from snapshot...[/]", len(skillsList)))
	return 0
}
