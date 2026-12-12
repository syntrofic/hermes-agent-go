package server

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/profiledesc"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func kbConfig() *pyval.Map {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return pyval.NewMap()
	}
	return cfg
}
func kbText(v any) string {
	if v == nil {
		return ""
	}
	switch v.(type) {
	case string, int, int64, float64:
		return strings.TrimSpace(pyval.Str(v))
	}
	return ""
}
func kbGet(cfg *pyval.Map, path string, def any) any {
	if cfg == nil {
		return def
	}
	if v, ok := config.GetNested(cfg, strings.Split(path, ".")); ok && v != nil {
		return v
	}
	return def
}
func (k *kanbanRequest) preferences() {
	cfg := kbConfig()
	data := kbRow{"default_tenant": "", "lane_by_profile": true, "include_archived_by_default": false, "render_markdown": true}
	for key, def := range data {
		data[key] = kbGet(cfg, "dashboard.kanban."+key, def)
	}
	k.send(data)
}

func kbValidProfile(name string) bool {
	if name == "default" {
		return true
	}
	if officialValidateProfileName(name) != "" {
		return false
	}
	_, ok := liveProfileHome(name)
	return ok
}
func (k *kanbanRequest) orchestration() {
	if k.r.Method == "PUT" {
		var body struct {
			Orchestrator *string `json:"orchestrator_profile"`
			Assignee     *string `json:"default_assignee"`
			Decompose    *bool   `json:"auto_decompose"`
			Promote      *bool   `json:"auto_promote_children"`
		}
		if !k.decode(&body) {
			return
		}
		edits := []config.KV{}
		for _, item := range []struct {
			name  string
			value *string
		}{{"orchestrator_profile", body.Orchestrator}, {"default_assignee", body.Assignee}} {
			if item.value == nil {
				continue
			}
			value := strings.TrimSpace(*item.value)
			if value != "" && !kbValidProfile(value) {
				k.fail(400, "profile '"+value+"' does not exist")
				return
			}
			edits = append(edits, config.KV{Key: "kanban." + item.name, Value: value})
		}
		if body.Decompose != nil {
			edits = append(edits, config.KV{Key: "kanban.auto_decompose", Value: *body.Decompose})
		}
		if body.Promote != nil {
			edits = append(edits, config.KV{Key: "kanban.auto_promote_children", Value: *body.Promote})
		}
		if len(edits) > 0 {
			dashboardConfigLock.Lock()
			defer dashboardConfigLock.Unlock()
			path := home.ConfigPath()
			if !dashboardFileAllowed(path) {
				k.fail(400, "configuration path unavailable")
				return
			}
			if err := config.WriteConfigKeys(path, edits...); err != nil {
				k.fail(500, "failed to save config")
				return
			}
		}
	}
	active := servingProfileName()
	cfg := kbConfig()
	data := kbRow{"active_profile": active}
	for _, key := range []string{"orchestrator_profile", "default_assignee"} {
		value := kbText(kbGet(cfg, "kanban."+key, ""))
		data[key] = value
		if value == "" || !kbValidProfile(value) {
			value = active
		}
		data["resolved_"+key] = value
	}
	for _, key := range []string{"auto_decompose", "auto_promote_children"} {
		data[key] = kbGet(cfg, "kanban."+key, true)
	}
	k.send(data)
}

func (k *kanbanRequest) profiles() {
	targets, code, problem := dashboardTargets("")
	if code != 0 {
		writeJSON(k.w, code, problem)
		return
	}
	rows := []kbRow{}
	for _, scope := range targets {
		profile := webappProfile(scope)
		rows = append(rows, kbRow{"name": scope.Name, "is_default": scope.Name == "default", "model": kbText(profile["model"]), "provider": kbText(profile["provider"]), "description": profile["description"], "description_auto": profile["description_auto"], "skill_count": len(profiledesc.SkillNames(scope.Home))})
	}
	k.send(kbRow{"profiles": rows})
}
func (k *kanbanRequest) profileEdit() {
	var body struct {
		Description string
		Overwrite   bool
	}
	if !k.decode(&body) {
		return
	}
	raw := k.r.PathValue("profile_name")
	name, invalid := officialNormalizeProfileName(raw)
	if invalid != nil || officialValidateProfileName(name) != "" {
		k.fail(400, "invalid profile name")
		return
	}
	dir, ok := liveProfileHome(name)
	if name == "default" {
		dir = home.Dir()
		ok = true
	}
	if !ok {
		if k.r.Method == "POST" {
			k.send(profiledesc.Outcome{Profile: name, Reason: "profile not found"})
			return
		}
		k.fail(404, "profile '"+raw+"' not found")
		return
	}
	if k.r.Method == "POST" {
		k.send(profiledesc.Describe(k.r.Context(), name, dir, body.Overwrite))
		return
	}
	text := strings.TrimSpace(body.Description)
	if err := profiledesc.Save(dir, text, false, true); err != nil {
		k.fail(500, "failed to update profile")
		return
	}
	k.send(kbRow{"ok": true, "profile": name, "description": text})
}

type kbChannel struct {
	Platform string `json:"platform"`
	Chat     string `json:"chat_id"`
	Thread   string `json:"thread_id"`
	Name     string `json:"name"`
}

func kbChannels() []kbChannel {
	cfg := kbConfig()
	byName := map[string]kbChannel{}
	names := strings.Fields("telegram slack discord whatsapp signal matrix feishu wechat email mattermost wecom qqbot dingtalk line sms zulip")
	for _, path := range []string{"platforms", "gateway.platforms"} {
		block, _ := kbGet(cfg, path, nil).(*pyval.Map)
		if block == nil {
			continue
		}
		for _, platform := range block.Keys {
			raw := kbGet(block, platform+".home_channel", nil)
			if raw == nil {
				continue
			}
			channel := kbChannel{Platform: platform}
			if item, ok := raw.(*pyval.Map); ok {
				channel.Chat = kbText(item.M["chat_id"])
				channel.Thread = kbText(item.M["thread_id"])
				channel.Name = kbText(item.M["name"])
			} else {
				channel.Chat = kbText(raw)
			}
			if channel.Chat != "" {
				byName[platform] = channel
				names = append(names, platform)
			}
		}
	}
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasSuffix(key, "_HOME_CHANNEL") {
			names = append(names, strings.ToLower(strings.TrimSuffix(key, "_HOME_CHANNEL")))
		}
	}
	sort.Strings(names)
	rows := []kbChannel{}
	for _, name := range slices.Compact(names) {
		h := byName[name]
		h.Platform = name
		prefix := strings.ToUpper(name) + "_HOME_CHANNEL"
		if chat, ok := config.GetEnvValue(prefix); ok && chat != "" {
			h.Chat, h.Thread, _ = strings.Cut(chat, ":")
			if t, ok := config.GetEnvValue(prefix + "_THREAD_ID"); ok {
				h.Thread = t
			}
			if label, ok := config.GetEnvValue(prefix + "_NAME"); ok {
				h.Name = label
			}
		}
		if h.Chat == "" {
			continue
		}
		if h.Name == "" {
			h.Name = "Home"
		}
		rows = append(rows, h)
	}
	return rows
}
func (k *kanbanRequest) homeChannels() {
	channels := kbChannels()
	var subs []kanban.NotifySub
	if id := k.r.URL.Query().Get("task_id"); id != "" {
		board, status, msg := kbBoardSlug(k.r.URL.Query().Get("board"), false)
		if status != 0 {
			k.fail(status, msg)
			return
		}
		db, _, err := kanban.OpenRW(board)
		if err != nil {
			k.fail(500, err.Error())
			return
		}
		defer db.Close()
		subs, err = kanban.ListNotifySubs(db, &id)
		if err != nil {
			k.fail(500, err.Error())
			return
		}
	}
	rows := []kbRow{}
	for _, h := range channels {
		subscribed := slices.ContainsFunc(subs, func(s kanban.NotifySub) bool {
			return s.Platform == h.Platform && s.ChatID == h.Chat && s.ThreadID == h.Thread
		})
		rows = append(rows, kbRow{"platform": h.Platform, "chat_id": h.Chat, "thread_id": h.Thread, "name": h.Name, "subscribed": subscribed})
	}
	k.send(kbRow{"home_channels": rows})
}
func (k *kanbanRequest) subscribe() {
	platform := k.r.PathValue("platform")
	for _, h := range kbChannels() {
		if h.Platform != platform {
			continue
		}
		var thread *string
		if h.Thread != "" {
			thread = &h.Thread
		}
		var err error
		if k.r.Method == "POST" {
			if !k.taskExists() {
				return
			}
			profile := servingProfileName()
			err = kanban.AddNotifySub(k.db, k.id, platform, h.Chat, thread, nil, nil, nil, &profile, nil, nil)
		} else {
			_, err = kanban.RemoveNotifySub(k.db, k.id, platform, h.Chat, thread)
		}
		k.result(kbRow{"ok": true, "task_id": k.id, "home_channel": h}, err)
		return
	}
	detail := fmt.Sprintf("No home channel configured for platform '%s'.", platform)
	if k.r.Method == "POST" {
		detail += " Set one from the messenger via /sethome, or configure gateway.platforms." + platform + ".home_channel in config.yaml."
	}
	k.fail(404, detail)
}

// Provider choices are local. The drawer cannot trigger a provider probe or
// disclose base URLs, credentials or headers from arbitrary config keys.
func (k *kanbanRequest) modelOptions() {
	cfg := kbConfig()
	type option struct {
		Slug   string   `json:"slug"`
		Label  string   `json:"label"`
		Models []string `json:"models"`
	}
	rows := []*option{}
	index := map[string]*option{}
	add := func(slug string, m *pyval.Map) {
		slug = strings.ToLower(strings.TrimSpace(slug))
		if slug == "" || slug == "auto" || m == nil {
			return
		}
		item := index[slug]
		if item == nil {
			label := kbText(m.M["name"])
			if spec, ok := provider.Lookup(slug); ok && label == "" {
				label = spec.DisplayName
			}
			if label == "" {
				label = slug
			}
			item = &option{Slug: slug, Label: label}
			index[slug] = item
			rows = append(rows, item)
		}
		appendID := func(id string) {
			if id != "" && !slices.Contains(item.Models, id) {
				item.Models = append(item.Models, id)
			}
		}
		for _, key := range []string{"default", "model", "default_model"} {
			appendID(kbText(m.M[key]))
		}
		switch models := m.M["models"].(type) {
		case *pyval.Map:
			for _, id := range models.Keys {
				appendID(id)
			}
		case []any:
			for _, raw := range models {
				if m, ok := raw.(*pyval.Map); ok {
					appendID(kbText(m.M["id"]))
				} else {
					appendID(kbText(raw))
				}
			}
		}
	}
	if model, ok := cfg.M["model"].(*pyval.Map); ok {
		add(kbText(model.M["provider"]), model)
	}
	if providers, ok := cfg.M["providers"].(*pyval.Map); ok {
		for _, slug := range providers.Keys {
			m, _ := providers.M[slug].(*pyval.Map)
			add(slug, m)
		}
	}
	for _, key := range []string{"custom_providers", "fallback_providers"} {
		list, _ := cfg.M[key].([]any)
		for _, v := range list {
			m, ok := v.(*pyval.Map)
			if !ok {
				continue
			}
			slug := kbText(m.M["provider"])
			if key == "custom_providers" {
				if name := kbText(m.M["name"]); name != "" {
					slug = "custom:" + strings.ReplaceAll(name, " ", "-")
				}
			}
			add(slug, m)
		}
	}
	rows = slices.DeleteFunc(rows, func(o *option) bool { return len(o.Models) == 0 })
	k.send(kbRow{"providers": rows})
}
