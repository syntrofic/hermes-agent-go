package tools

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/connectors"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

const (
	catalogSearchLimit = 10
	catalogNotHere     = "manage_catalog is available only in the Hermes desktop app, where the approval card can be drawn. Tell the user to install from a terminal instead: `hermes plugins install <id>` for a plugin, `hermes skills install <id>` for a skill."
	catalogInstallNote = "Settled once; do not re-offer a row the user skipped. Each installed row names target_profile: its tools and skills are live now in that profile's open chats and in every new chat of it; they are callable in this chat only when this chat runs in that profile. A failed row carries the reason in detail."
)

var catalogCommitSHA = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

type catalogRunner struct {
	env      Env
	op       *connectors.Operation
	backend  CatalogBackend
	facts    map[string]any
	approved map[string]map[string]string
	work     map[string]*catalogWork
	byName   map[string]*connectors.Target
}

type catalogWork struct {
	done    chan struct{}
	outcome CatalogPluginResult
	skill   CatalogSkillResult
	err     error
}

func ManageCatalog(args map[string]any, env Env) string {
	if message := checkCatalogArgs(args); message != "" {
		return officialJSON(map[string]any{"error": message})
	}
	if env.ConnectionCallback == nil || !env.CardSurface {
		return officialJSON(map[string]any{"error": catalogNotHere})
	}
	if argString(args, "action", "") == "search" {
		return officialJSON(searchCatalog(argString(args, "query", ""), argString(args, "kind", ""), env))
	}
	return installCatalog(args, env)
}

func checkCatalogArgs(args map[string]any) string {
	allowed := map[string]bool{"action": true, "kind": true, "query": true, "items": true, "reason": true}
	unknown := []string{}
	for key := range args {
		if !allowed[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Sprintf("unknown parameter(s) %s: manage_catalog takes action, kind, query, items and reason. The host decides source, version, profile and settings.", strings.Join(unknown, ", "))
	}
	action := argString(args, "action", "")
	if action != "search" && action != "install" {
		return "action must be one of search, install."
	}
	kind := argString(args, "kind", "")
	if kind != "" && kind != "plugin" && kind != "skill" {
		return "kind must be one of plugin, skill."
	}
	if action == "search" {
		return ""
	}
	raw, ok := args["items"].([]any)
	if !ok || len(raw) == 0 {
		return "install needs 'items': [{\"kind\": \"plugin\", \"id\": \"<catalog id>\"}, ...]."
	}
	for _, item := range raw {
		row, ok := item.(map[string]any)
		if !ok {
			return "every item is an object {kind, id}."
		}
		extra := []string{}
		for key := range row {
			if key != "kind" && key != "id" {
				extra = append(extra, key)
			}
		}
		if len(extra) > 0 {
			sort.Strings(extra)
			return fmt.Sprintf("unknown item field(s) %s: an item is {kind, id}. The host decides source, version, profile and settings.", strings.Join(extra, ", "))
		}
		if argString(row, "kind", "") == "" || strings.TrimSpace(argString(row, "id", "")) == "" || argString(row, "kind", "") != "plugin" && argString(row, "kind", "") != "skill" {
			return "every item needs kind (plugin or skill) and a non-empty id."
		}
	}
	return ""
}

func catalogBackendFor(env Env) CatalogBackend {
	if env.CatalogBackend != nil {
		return env.CatalogBackend
	}
	return goCatalogBackend{}
}

func searchCatalog(query, kind string, env Env) map[string]any {
	rows := []any{}
	if kind == "" || kind == "plugin" {
		installed := installedCatalogPlugins(connectionProfileHome(env))
		for _, entry := range plugins.FilterCatalog(plugins.LoadCatalogLive(connectionProfileHome(env)), query) {
			if len(rows) >= catalogSearchLimit {
				break
			}
			rows = append(rows, map[string]any{
				"id": entry.Name, "kind": "plugin", "display": catalogDisplay(entry.Title, entry.Name),
				"tier": entry.Tier, "platforms": append([]string{}, entry.Platforms...), "installed": installed[entry.Name],
			})
		}
	}
	if (kind == "" || kind == "skill") && strings.TrimSpace(query) != "" {
		hub := skills.HubForProfile(connectionProfileHome(env))
		for _, meta := range skills.UnifiedSearch(query, skills.DefaultSources(), "all", catalogSearchLimit) {
			tier := "community"
			if meta.Source == "official" {
				tier = "official"
			}
			rows = append(rows, map[string]any{
				"id": meta.Identifier, "kind": "skill", "display": meta.Name, "tier": tier,
				"platforms": []string{}, "installed": catalogSkillInstalled(hub, meta),
			})
		}
	}
	return map[string]any{"results": rows, "installed_in": catalogProfileLabel(connectionProfileHome(env))}
}

func installedCatalogPlugins(home string) map[string]bool {
	out := map[string]bool{}
	for _, row := range plugins.ReadInstallMetadata(home) {
		block, _ := row["catalog"].(map[string]any)
		name, _ := block["name"].(string)
		if name != "" {
			out[name] = true
		}
	}
	return out
}

func catalogSkillInstalled(hub skills.ProfileHub, meta skills.SkillMeta) bool {
	for _, entry := range hub.Lock().ListInstalled() {
		if entry.Name == meta.Identifier || entry.Str("identifier") == meta.Identifier {
			return true
		}
		if entry.Str("source") == meta.Source && entry.Str("name") == meta.Name {
			return true
		}
	}
	return false
}

func installCatalog(args map[string]any, env Env) string {
	rawItems, _ := args["items"].([]any)
	targets := []*connectors.Target{}
	seen := map[string]bool{}
	for _, raw := range rawItems {
		row, _ := raw.(map[string]any)
		kind := argString(row, "kind", "")
		id := strings.TrimSpace(argString(row, "id", ""))
		key := kind + "\x00" + id
		if seen[key] {
			continue
		}
		seen[key] = true
		targets = append(targets, &connectors.Target{Name: id, Kind: kind, Action: "install", State: "pending"})
	}
	runner := &catalogRunner{
		env: env, backend: catalogBackendFor(env), facts: map[string]any{},
		approved: map[string]map[string]string{}, work: map[string]*catalogWork{}, byName: map[string]*connectors.Target{},
	}
	for _, target := range targets {
		runner.byName[target.Name] = target
	}
	now := time.Now()
	op := connectors.NewOperation(connectionProfileHome(env), connectionSessionKey(env), connectionOwner(env), targets, now)
	runner.op = op
	opened, err := connectors.Open(op)
	if err != nil {
		return officialJSON(map[string]any{"error": "a connection operation is already open in this session; it settles when the user finishes with the card, on Continue, or at its deadline. Do not start another."})
	}
	defer connectors.Close(opened)
	runner.op = opened
	runner.prepare()
	opened.SettleIfResolved(now)
	if !opened.Settled() {
		if answer := env.ConnectionCallback(opened.RequestPayload()); answer != nil {
			runner.applyAnswer(answer)
			respondToConnectionCard(opened, answer)
		}
		watchCatalogOperation(env, opened, runner)
	}
	payload := connectionOperationResult(opened, false)
	payload["status"], payload["note"] = "settled", catalogInstallNote
	return officialJSON(payload)
}

func catalogProfileLabel(home string) string {
	if filepath.Base(filepath.Dir(filepath.Clean(home))) == "profiles" {
		return filepath.Base(filepath.Clean(home))
	}
	return "default"
}

func catalogDisplay(title, identifier string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	leaf := strings.TrimRight(identifier, "/")
	if index := strings.LastIndex(leaf, "/"); index >= 0 {
		leaf = leaf[index+1:]
	}
	parts := strings.FieldsFunc(leaf, func(r rune) bool { return r == '-' || r == '_' })
	for i, part := range parts {
		runes := []rune(strings.ToLower(part))
		if len(runes) > 0 {
			runes[0] = []rune(strings.ToUpper(string(runes[0])))[0]
		}
		parts[i] = string(runes)
	}
	if len(parts) == 0 {
		return identifier
	}
	return strings.Join(parts, " ")
}

func firstCatalogSentence(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if index := strings.Index(text, ". "); index >= 0 {
		return text[:index+1]
	}
	return text
}

func (r *catalogRunner) prepare() {
	for _, target := range r.op.Targets {
		if target.Extra == nil {
			target.Extra = map[string]any{}
		}
		target.Extra["display"] = catalogDisplay("", target.Name)
		target.Extra["target_profile"] = catalogProfileLabel(connectionProfileHome(r.env))
		if err := r.resolve(target); err != nil {
			r.fail(target, err)
		}
	}
}

func (r *catalogRunner) resolve(target *connectors.Target) error {
	if target.Kind == "plugin" {
		entry, err := r.backend.PluginEntry(r.env, target.Name)
		if err != nil {
			return err
		}
		if err := r.backend.RefusePlugin(entry); err != nil {
			return err
		}
		r.facts[target.Name] = entry
		target.Extra = map[string]any{
			"display": catalogDisplay("", entry.Name), "description": firstCatalogSentence(entry.Description),
			"tier": entry.Tier, "repo": entry.Repo, "sha": entry.SHA,
			"requires_hermes": nonEmptyNil(entry.RequiresHermes), "has_desktop_half": false,
			"target_profile": catalogProfileLabel(connectionProfileHome(r.env)),
		}
		if len(entry.Platforms) > 0 {
			target.Extra["platforms"] = append([]string{}, entry.Platforms...)
		}
		if entry.Subdir != "" {
			target.Extra["subdir"] = entry.Subdir
		}
		fields := []any{}
		for _, name := range entry.RequiresEnv {
			fields = append(fields, map[string]any{"name": name, "required": false, "secret": true, "default": ""})
		}
		target.Extra["required_env"] = fields
		return nil
	}
	meta, err := r.backend.SkillMeta(r.env, target.Name)
	if err != nil {
		return err
	}
	r.facts[target.Name] = meta
	tier := "community"
	if meta.Source == "official" {
		tier = "official"
	}
	target.Extra = map[string]any{
		"display":     nonEmptyString(meta.Name, catalogDisplay("", target.Name)),
		"description": firstCatalogSentence(meta.Description), "tier": tier,
		"target_profile": catalogProfileLabel(connectionProfileHome(r.env)),
	}
	return nil
}

func nonEmptyNil(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nonEmptyString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func catalogDeclaredEnv(fact any) []string {
	if entry, ok := fact.(CatalogPluginEntry); ok {
		return entry.RequiresEnv
	}
	return nil
}

func (r *catalogRunner) applyAnswer(answer map[string]any) {
	rows, _ := answer["targets"].([]any)
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row == nil {
			continue
		}
		name := strings.TrimSpace(argString(row, "name", ""))
		target := r.byName[name]
		if target == nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(argString(row, "status", ""))) {
		case "skipped":
			_ = r.op.Transition(name, "skipped", "user", nil)
		case "approved":
			if target.State == "pending" || target.State == "failed" {
				r.approve(target, answerStringMap(row["env"]))
			}
		}
	}
}

var catalogOptionKeys = map[string]bool{"target_profile": true, "agent_half": true, "desktop_half": true, "enable": true, "force": true, "ref": true}

func (r *catalogRunner) approve(target *connectors.Target, env map[string]string) {
	approved := map[string]string{}
	for key, value := range r.approved[target.Name] {
		approved[key] = value
	}
	for key, value := range env {
		approved[key] = value
	}
	if _, ok := r.facts[target.Name]; !ok {
		if err := r.resolve(target); err != nil {
			r.fail(target, err)
			return
		}
	}
	if target.Kind == "plugin" && approved["agent_half"] == "0" {
		r.fail(target, errors.New("only the desktop half was selected; install it from Settings, Plugins"))
		return
	}
	if pin := approved["ref"]; pin != "" && !catalogCommitSHA.MatchString(pin) {
		r.fail(target, errors.New("the pin must be a full 40-character commit SHA"))
		return
	}
	declared := map[string]bool{}
	for _, key := range catalogDeclaredEnv(r.facts[target.Name]) {
		declared[key] = true
	}
	undeclared := []string{}
	for key := range approved {
		if !catalogOptionKeys[key] && !declared[key] {
			undeclared = append(undeclared, key)
		}
	}
	if len(undeclared) > 0 {
		sort.Strings(undeclared)
		r.fail(target, fmt.Errorf("'%s' does not declare %s", target.Name, strings.Join(undeclared, ", ")))
		return
	}
	profile, err := resolveCatalogProfile(r.env, approved["target_profile"])
	if err != nil {
		r.fail(target, err)
		return
	}
	r.approved[target.Name] = approved
	actor := "backend_watcher"
	if target.State == "failed" {
		actor = "user"
	}
	force := catalogFlag(approved["force"], false)
	enable := catalogFlag(approved["enable"], true)
	fields := map[string]any{
		"detail": "", "target_profile": catalogProfileLabel(profile),
		"approved": map[string]any{"force": force, "enable": enable, "ref": nonEmptyNil(approved["ref"])},
	}
	if err := r.op.Transition(target.Name, "initiated", actor, fields); err != nil {
		return
	}
	r.spawn(target, profile, force, enable, approved)
}

func catalogFlag(value string, fallback bool) bool {
	if value == "" {
		return fallback
	}
	return value == "1"
}

func (r *catalogRunner) spawn(target *connectors.Target, profile string, force, enable bool, approved map[string]string) {
	work := &catalogWork{done: make(chan struct{})}
	r.work[target.Name] = work
	go func() {
		for key, value := range approved {
			if catalogOptionKeys[key] || value == "" {
				continue
			}
			if err := r.backend.SaveCredential(profile, key, value); err != nil {
				work.err = err
				close(work.done)
				r.op.Wake()
				return
			}
		}
		if target.Kind == "skill" {
			meta := r.facts[target.Name].(CatalogSkillMeta)
			identifier := nonEmptyString(meta.Identifier, target.Name)
			work.skill, work.err = r.backend.InstallSkill(r.env, identifier, meta.Source, profile, force)
		} else {
			work.outcome, work.err = r.backend.InstallPlugin(r.env, target.Name, profile, force, enable, approved["ref"], func(string) {})
		}
		close(work.done)
		r.op.Wake()
	}()
}

func watchCatalogOperation(env Env, op *connectors.Operation, runner *catalogRunner) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if op.Settled() {
			return
		}
		now := time.Now()
		if !now.Before(op.DeadlineAt) {
			op.Settle("deadline", now)
			return
		}
		runner.observe()
		if op.SettleIfResolved(now) || op.Settled() {
			return
		}
		select {
		case <-ticker.C:
		case <-connectionContext(env).Done():
			op.Settle("interrupt", time.Now())
			return
		}
	}
}

func (r *catalogRunner) observe() {
	for _, target := range r.op.Targets {
		work := r.work[target.Name]
		if work == nil || target.State != "initiated" {
			continue
		}
		select {
		case <-work.done:
			delete(r.work, target.Name)
			if work.err != nil {
				r.fail(target, work.err)
				continue
			}
			r.installed(target, work)
		default:
		}
	}
}

func (r *catalogRunner) installed(target *connectors.Target, work *catalogWork) {
	if target.Kind == "skill" {
		detail := ""
		if work.skill.AlreadyInstalled {
			detail = "already installed; left as it is (Advanced, force reinstall replaces it)"
		}
		fields := map[string]any{
			"skill": work.skill.Name, "tools": []string{}, "already_installed": work.skill.AlreadyInstalled,
			"detail": detail,
		}
		if work.skill.UpstreamRepo != "" {
			fields["upstream_repo"] = work.skill.UpstreamRepo
			thirdParty := "third-party content from https://github.com/" + work.skill.UpstreamRepo + " (not maintained by Nous Research)"
			if detail != "" {
				detail += "; " + thirdParty
			} else {
				detail = thirdParty
			}
			fields["detail"] = detail
		}
		_ = r.op.Transition(target.Name, "connected", "backend_watcher", fields)
		return
	}
	result := work.outcome
	if !result.OK {
		r.fail(target, errors.New(firstNonEmpty(result.Error, "the install failed")))
		return
	}
	notes := []string{}
	for _, server := range result.ServerErrors {
		notes = append(notes, fmt.Sprintf("MCP server %s not connected: %s", server["name"], firstNonEmpty(fmt.Sprint(server["error"]), "unknown error")))
	}
	if !result.Enabled {
		notes = append(notes, "installed but not enabled")
	}
	if len(result.MissingEnv) > 0 {
		notes = append(notes, "set "+strings.Join(result.MissingEnv, ", ")+" to finish setup")
	}
	fields := map[string]any{
		"tools": append([]string{}, result.Tools...), "enabled": result.Enabled,
		"missing_env": append([]string{}, result.MissingEnv...), "server_errors": result.ServerErrors,
		"detail": strings.Join(notes, "; "),
	}
	if len(result.Skills) > 0 {
		fields["skill"] = result.Skills[0]
	}
	_ = r.op.Transition(target.Name, "connected", "backend_watcher", fields)
}

func (r *catalogRunner) fail(target *connectors.Target, err error) {
	text := err.Error()
	for key, value := range r.approved[target.Name] {
		if !catalogOptionKeys[key] && len(value) > 3 {
			text = strings.ReplaceAll(text, value, "[REDACTED]")
		}
	}
	text = redact.Force(text)
	if target.State == "failed" {
		_ = r.op.Refresh(target.Name, text, "", "backend_watcher")
		return
	}
	_ = r.op.Transition(target.Name, "failed", "backend_watcher", map[string]any{"detail": text})
}

func validCatalogLabel(text string) bool {
	return utf8.RuneCountInString(text) <= 32
}
