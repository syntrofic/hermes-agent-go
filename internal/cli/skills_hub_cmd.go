package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
	return installSkill(c, strArg(c, "identifier"), strArg(c, "category"), boolArg(c, "force"), boolArg(c, "yes"), strArg(c, "name"))
}

// installSkill is do_install for CLI (skip_confirm when yes). Returns 0/1 like official router.
func installSkill(c *Ctx, identifier, category string, force, yes bool, nameOverride string) int {
	return installSkillFrom(c, identifier, category, force, yes, nameOverride, nil)
}

func installSkillFrom(c *Ctx, identifier, category string, force, yes bool, nameOverride string, update *skillReinstall) int {
	w := c.Stdout
	if err := skills.EnsureHubDirs(); err != nil {
		hubPrintError(w, err.Error())
		return 1
	}
	if update == nil && nameOverride == "" {
		if builtin, err := skills.InstallBundled(identifier); err != nil {
			hubPrintError(w, err.Error())
			return 1
		} else if builtin != nil {
			if builtin.Restored {
				hubPrint(w, fmt.Sprintf("[bold green]Restored built-in skill:[/] %s [dim](%s)[/]\n", builtin.Name, builtin.Path))
				if !boolArg(c, "now") {
					hubPrint(w, "[dim]Skill will be available in your next session.[/]")
					hubPrint(w, "[dim]Use /reset to start a new session now, or --now to activate immediately (invalidates prompt cache).[/]\n")
				}
			} else {
				where := ""
				if builtin.Path != "" {
					where = " at " + builtin.Path
				}
				hubPrint(w, fmt.Sprintf("[green]'%s' is a built-in skill and is already available%s.[/]\n", builtin.Name, where))
			}
			return 0
		}
	}
	sources := skillInstallSources(c, identifier, update)
	if len(sources) == 0 {
		return 1
	}
	id, meta, bundle, src := skills.ResolveIdentifier(identifier, sources)
	if id == "" && bundle == nil {
		hubPrint(w, "\n[bold]Fetching:[/] "+identifier)
		hubPrintError(w, fmt.Sprintf("Could not find '%s' in any source.", identifier))
		return 1
	}
	hubPrint(w, "\n[bold]Fetching:[/] "+id)
	if bundle == nil {
		// Error soft-wrap (no trailing blank) then tip at console width — official adjacency.
		fmt.Fprint(w, rich.Print("[bold red]Error:[/] "+fmt.Sprintf("Could not download '%s'.", id), 1<<20))
		slug := id
		if i := strings.LastIndex(id, "/"); i >= 0 {
			slug = id[i+1:]
		}
		hubPrint(w, fmt.Sprintf("Check the name with [bold]hermes skills search %s[/] and check your internet connection. If it keeps failing, run [bold]hermes doctor[/].\n", slug))
		return 1
	}
	if !resolveURLSkillName(c, bundle, meta, nameOverride, yes) {
		return 1
	}
	if update != nil && bundle.Name != update.row.Name {
		hubPrintError(w, "Downloaded skill name does not match the installed skill.")
		return 1
	}
	if bundle.Source == "url" && category == "" && !yes {
		category = promptSkillCategory(c)
	}
	existing, ok := skills.NewLockFile().Get(bundle.Name)
	if ok && len(existing.M.Keys) > 0 {
		hubPrint(w, fmt.Sprintf("[yellow]Warning:[/] '%s' is already installed at %s", bundle.Name, existing.Str("install_path")))
		if !force && update == nil {
			hubPrint(w, "Use --force to reinstall.\n")
			return 0
		}
	}
	if update == nil && category == "" && src != nil && src.SourceID() == "official" {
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
	relQ := qPath
	if r, err := filepath.Rel(skills.SkillsDir(), qPath); err == nil {
		relQ = filepath.ToSlash(r)
	}
	hubPrint(w, "[dim]Quarantined to "+relQ+"[/]")
	hubPrint(w, "[bold]Running security scan...[/]")
	scanSrc, scanTrust := skills.ScanSourceForInstall(bundle, meta, id, src)
	result, prov := skills.ScanSkillCached(qPath, scanSrc, skills.SourceURLForBundle(bundle), filepath.Join(skills.HubDir(), "scan-cache"), scanTrust)
	hubPrint(w, skills.FormatScanReport(result))
	allowed, _ := skills.ShouldAllowInstall(result, force)
	status := "fresh"
	if prov["fresh"] == false {
		status = "cached"
	}
	hubPrint(w, fmt.Sprintf("[dim]Scan provenance: %s; scanner %s; hash %s[/]",
		status, skills.ScannerVersion, prov["bundle_hash"]))
	hubPrint(w, fmt.Sprintf("[dim]Source: %s; scanned %s; rules: %s[/]",
		prov["source_url"], prov["scanned_at"], rulesJoin(prov["rules"])))
	if allowed != 1 {
		hubPrint(w, "\n[bold red]Not installed:[/] "+skills.ScanBlockMessage(result, id))
		skills.AppendAuditLog("BLOCKED", bundle.Name, bundle.Source, bundle.TrustLevel, result.Verdict, fmt.Sprintf("%d_findings", len(result.Findings)))
		return 1
	}
	if !force && !yes && !confirmSkillInstall(c, bundle, category, src) {
		return 0
	}
	if update != nil && !skillUpdateUnchanged(update) {
		hubPrintError(w, "Skill changed during update. Please check the installed files.")
		return 1
	}
	installDir, err := skills.InstallFromQuarantine(qPath, bundle.Name, category, bundle, result, prov)
	if err != nil {
		hubPrintError(w, err.Error())
		return 1
	}
	installedOK = true
	root := skills.SkillsDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	relInst, _ := filepath.Rel(root, installDir)
	hubPrint(w, "[bold green]Installed:[/] "+filepath.ToSlash(relInst))
	var keys []string
	for k := range bundle.Files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for i, key := range keys {
		if key == "SKILL.md" {
			copy(keys[1:i+1], keys[:i])
			keys[0] = key
			break
		}
	}
	hubPrint(w, "[dim]Files: "+strings.Join(keys, ", ")+"[/]")
	if src != nil && src.SourceID() == "official" && (yes || force) {
		if repo, _ := bundle.Metadata["upstream_repo"].(string); repo != "" {
			hubPrint(w, "[yellow]Third-party content:[/] '"+bundle.Name+"' installs the live default branch of [cyan]https://github.com/"+repo+"[/] (not maintained by Nous Research).")
		}
	}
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
	name := strArg(c, "name")
	force := boolArg(c, "force")
	updates := []skills.CheckRow{}
	for _, row := range skills.CheckWithSources(name, skills.DefaultSources()) {
		if row.Status == "update_available" {
			updates = append(updates, row)
		}
	}
	return applySkillUpdates(c, updates, force)
}

func cmdSkillsPublish(c *Ctx) int {
	w := c.Stdout
	skillPath := strArg(c, "skill_path")
	target := strArg(c, "to")
	if target == "" {
		target = "github"
	}
	repo := strArg(c, "repo")
	path := skillPath
	if !filepath.IsAbs(path) {
		path = filepath.Join(skills.SkillsDir(), path)
	}
	md := filepath.Join(path, "SKILL.md")
	if !existsPath(md) {
		hubPrintError(w, "No SKILL.md found at "+path)
		return 0
	}
	b, err := os.ReadFile(md)
	if err != nil {
		hubPrintError(w, "No SKILL.md found at "+path)
		return 0
	}
	content := string(b)
	if strings.HasPrefix(content, "\ufeff") {
		content = content[len("\ufeff"):]
	}
	fm, _ := skills.ParseFrontmatter(content)
	name, _ := fm["name"].(string)
	if name == "" {
		name = filepath.Base(path)
	}
	desc, _ := fm["description"].(string)
	if strings.TrimSpace(desc) == "" {
		hubPrintError(w, "SKILL.md must have a 'description' in frontmatter.")
		return 0
	}
	hubPrint(w, fmt.Sprintf("[bold]Scanning '%s' before publish...[/]", name))
	result := skills.ScanSkill(path, "self", "")
	hubPrint(w, skills.FormatScanReport(result))
	if result.Verdict == "dangerous" {
		hubPrint(w, "[bold red]Cannot publish a skill with DANGEROUS verdict.[/]\n")
		return 0
	}
	switch target {
	case "github":
		if repo == "" {
			hubPrintError(w, "--repo required for GitHub publish.\nUsage: hermes skills publish <path> --to github --repo owner/repo")
			return 0
		}
		tok := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
		if tok == "" {
			tok = strings.TrimSpace(os.Getenv("GH_TOKEN"))
		}
		if tok == "" {
			hubPrintError(w, "GitHub authentication required.\nSet GITHUB_TOKEN in "+displayHermesHome()+"/.env or run 'gh auth login'.")
			return 0
		}
		hubPrint(w, fmt.Sprintf("[bold]Publishing '%s' to %s...[/]", name, repo))
		ok, msg := skills.GitHubPublish(path, name, repo)
		if ok {
			hubPrint(w, "[bold green]"+msg+"[/]\n")
			return 0
		}
		hubPrintError(w, msg)
		return 0
	case "clawhub":
		hubPrint(w, "[yellow]ClawHub publishing is not yet supported. Submit manually at https://clawhub.ai/submit[/]\n")
		return 0
	default:
		hubPrint(w, fmt.Sprintf("[bold red]Unknown target:[/] %s. Use 'github' or 'clawhub'.\n", target))
		return 0
	}
}

func displayHermesHome() string {
	hh := os.Getenv("HERMES_HOME")
	if hh == "" {
		return "~/.hermes"
	}
	home := os.Getenv("HOME")
	if home != "" {
		if rel, err := filepath.Rel(home, hh); err == nil && !strings.HasPrefix(rel, "..") {
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(hh)
}

func cmdSkillsSnapshotImport(c *Ctx) int {
	w := c.Stdout
	input := strArg(c, "input")
	force := boolArg(c, "force")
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
	hubPrint(w, fmt.Sprintf("[bold]Importing %d skill(s) from snapshot...[/]\n", len(skillsList)))
	var failed []string
	for _, entry := range skillsList {
		m, _ := entry.(map[string]any)
		identifier, _ := m["identifier"].(string)
		name, _ := m["name"].(string)
		category, _ := m["category"].(string)
		if identifier == "" {
			label := name
			if label == "" {
				label = "?"
			}
			hubPrint(w, fmt.Sprintf("[yellow]Skipping entry with no identifier: %s[/]", label))
			continue
		}
		label := name
		if label == "" {
			label = identifier
		}
		hubPrint(w, fmt.Sprintf("[bold]--- %s ---[/]", label))
		code := installSkill(c, identifier, category, force, true, "")
		if code != 0 {
			if name == "" {
				name = identifier
			}
			failed = append(failed, name)
		}
	}
	if len(failed) > 0 {
		hubPrint(w, fmt.Sprintf("[bold red]Snapshot import incomplete.[/] Not installed: %s (see the messages above).\n", strings.Join(failed, ", ")))
		return 1
	}
	hubPrint(w, "[bold green]Snapshot import complete.[/]\n")
	return 0
}
