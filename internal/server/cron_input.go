package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
)

type cronCreateForm struct {
	Paused       bool     `json:"paused"`
	PausedReason string   `json:"paused_reason"`
	Prompt       string   `json:"prompt"`
	Schedule     *string  `json:"schedule"`
	Name         string   `json:"name"`
	Deliver      string   `json:"deliver"`
	Repeat       any      `json:"repeat"`
	Skills       []string `json:"skills"`
	Model        string   `json:"model"`
	Provider     string   `json:"provider"`
	BaseURL      string   `json:"base_url"`
	Script       string   `json:"script"`
	Context      any      `json:"context_from"`
	Tools        []string `json:"enabled_toolsets"`
	Workdir      string   `json:"workdir"`
	NoAgent      bool     `json:"no_agent"`
	Timezone     string   `json:"timezone"`
	Grace        any      `json:"grace_minutes"`
	CatchUp      *bool    `json:"catch_up"`
	WrapResponse *bool    `json:"wrap_response"`
}

func cronFormList(raw any, key string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	values := []string{}
	switch v := raw.(type) {
	case string:
		values = strings.FieldsFunc(v, func(c rune) bool { return c == ',' || c == '\n' })
	case []any:
		for _, item := range v {
			if _, ok := item.(string); !ok {
				return nil, fmt.Errorf("%s must contain strings", key)
			}
			values = append(values, item.(string))
		}
	case []string:
		values = v
	default:
		return nil, fmt.Errorf("%s must be a list, a delimited string, or null", key)
	}
	result := []string{}
	for _, s := range values {
		if clean := strings.TrimSpace(s); clean != "" {
			result = append(result, clean)
		}
	}
	return result, nil
}

func cronFormRepeat(v any, create bool) (int, error) {
	value := strings.ToLower(kbText(v))
	if n, ok := v.(float64); ok {
		value = strconv.FormatFloat(n, 'f', -1, 64)
	}
	switch value {
	case "once", "one", "1x":
		return 1, nil
	case "forever", "infinite", "inf", "none":
		return 0, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("Invalid repeat value %q: use an integer, 'forever', or 'once'.", value)
	}
	if _, numeric := v.(float64); create && numeric && n < 1 {
		return 0, errors.New("repeat must be a positive integer")
	}
	return max(0, n), nil
}

func cronFormScript(home, value string) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" {
		return "", nil
	}
	root := filepath.Join(home, "scripts")
	if filepath.IsAbs(text) {
		var err error
		if text, err = filepath.Rel(root, text); err != nil {
			return "", err
		}
	}
	text = filepath.Clean(text)
	if !filepath.IsLocal(text) {
		return "", fmt.Errorf("script must be inside %s", root)
	}
	path := root
	for _, part := range append([]string{"."}, strings.Split(text, string(os.PathSeparator))...) {
		path = filepath.Join(path, part)
		st, e := os.Lstat(path)
		if e != nil {
			return "", fmt.Errorf("script does not exist: %s", filepath.Join(root, text))
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("script must be inside %s", root)
		}
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("script is not a file: %s", path)
	}
	return text, cron.ValidateScriptPath(home, text, true)
}

func cronFormDeliver(value any) (string, error) {
	values, e := cronFormList(value, "deliver")
	if e != nil {
		return "", e
	}
	for _, s := range values {
		kind, name, has := strings.Cut(s, ":")
		if !has || kind != "bot-chat" || name == "" {
			continue
		}
		if _, code, _ := resolveDashboardProfile(name, true); code != 0 {
			return "", fmt.Errorf("bot-chat delivery profile '%s' not found on this gateway's machine. Bot Chat delivery is machine-local — use a profile that exists here (hermes profile list), or omit the name (deliver='bot-chat') for the job's own profile.", name)
		}
	}
	return strings.Join(values, ","), nil
}

func (c *dashboardCron) validateJob(record map[string]any) error {
	raw := kbText(record["base_url"])
	if raw == "" {
		return nil
	}
	name := kbText(record["provider"])
	if spec, ok := provider.Lookup(name); ok && provider.SameOrigin(spec.BaseURL, raw) {
		return nil
	}
	cfg, err := config.LoadUser(filepath.Join(c.scope.Home, "config.yaml"))
	if err == nil && name != "" {
		for _, p := range []string{"model", "providers." + name} {
			if p == "model" && kbText(kbGet(cfg, "model.provider", nil)) != name {
				continue
			}
			if provider.SameOrigin(kbText(kbGet(cfg, p+".base_url", nil)), raw) {
				return nil
			}
		}
	}
	return errors.New("A named provider's stored credential may only be sent to its own endpoint (same scheme, host and port).")
}

func (c *dashboardCron) contextRefs(v any) ([]string, error) {
	refs, err := cronFormList(v, "context_from")
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		if strings.EqualFold(ref, "self") {
			continue
		}
		if _, e := c.store.Get(ref); e != nil {
			return nil, fmt.Errorf("context_from job '%s' not found in profile '%s'", ref, c.scope.Name)
		}
	}
	return refs, nil
}

func (c *dashboardCron) create(form cronCreateForm) (cron.Job, error) {
	var none cron.Job
	if form.Schedule == nil {
		return none, errors.New("schedule is required")
	}
	script, e := cronFormScript(c.scope.Home, form.Script)
	if e != nil {
		return none, e
	}
	refs, e := c.contextRefs(form.Context)
	if e != nil {
		return none, e
	}
	skills, _ := cronFormList(form.Skills, "skills")
	if form.NoAgent && script == "" {
		return none, errors.New("no_agent=True requires a script")
	}
	if script == "" && strings.TrimSpace(form.Prompt) == "" && len(skills) == 0 {
		return none, errors.New("agent cron jobs require a prompt, skill, or script")
	}
	if e = cron.CheckPrompt(form.Prompt); e != nil {
		return none, e
	}
	deliver, e := cronFormDeliver(form.Deliver)
	if e != nil {
		return none, e
	}
	fields := map[string]any{"base_url": strings.TrimRight(strings.TrimSpace(form.BaseURL), "/"), "context_from": refs}
	if form.Repeat != nil {
		n, e := cronFormRepeat(form.Repeat, true)
		if e != nil {
			return none, e
		}
		if n > 0 {
			fields["repeat"] = n
		}
	}
	if form.Grace != nil {
		fields["grace_minutes"] = form.Grace
	}
	if form.WrapResponse != nil {
		fields["wrap_response"] = *form.WrapResponse
	}
	opts := cron.CreateOpts{Prompt: form.Prompt, Name: form.Name, Schedule: *form.Schedule, Skills: skills, Model: strings.TrimSpace(form.Model), Provider: strings.TrimSpace(form.Provider), Script: script, Deliver: deliver,
		Workdir: strings.TrimSpace(form.Workdir), NoAgent: form.NoAgent, Timezone: strings.TrimSpace(form.Timezone), CatchUp: form.CatchUp, Paused: form.Paused, PausedReason: strings.TrimSpace(form.PausedReason),
		Initial: &cron.EditOptions{Fields: fields, ValidateRecord: c.validateJob}}
	if form.Tools != nil {
		opts.EnabledToolsets, _ = cronFormList(form.Tools, "enabled_toolsets")
	}
	return c.store.Create(opts)
}

const cronEditable = "name prompt schedule deliver failure_deliver skills skill repeat enabled model provider base_url reasoning_effort pinned script monitor_script monitor_url interpreter context_from enabled_toolsets attach_to_session workdir no_agent timezone grace_minutes catch_up wrap_response"

func (c *dashboardCron) edit(id string, v map[string]any) (map[string]any, error) {
	opt := cron.EditOptions{Fields: v, ValidateRecord: c.validateJob, ProtectEmptyAllowlist: true}
	cfg, _ := config.LoadUser(filepath.Join(c.scope.Home, "config.yaml"))
	opt.MainModel = kbText(kbGet(cfg, "model.default", kbGet(cfg, "model", nil)))
	opt.MainProvider = kbText(kbGet(cfg, "model.provider", nil))
	var invalid []string
	for key := range v {
		if !slices.Contains(strings.Fields(cronEditable), key) {
			invalid = append(invalid, key)
		}
	}
	if len(invalid) > 0 {
		slices.Sort(invalid)
		return nil, errors.New("Cron job field(s) cannot be updated: " + strings.Join(invalid, ", "))
	}
	for k, val := range v {
		var e error
		switch k {
		case "script", "monitor_script":
			v[k], e = cronFormScript(c.scope.Home, kbText(val))
		case "base_url":
			v[k] = strings.TrimRight(kbText(val), "/")
		case "deliver", "failure_deliver":
			v[k], e = cronFormDeliver(val)
			if k == "deliver" && v[k] == "" {
				v[k] = "local"
			}
		case "repeat":
			v[k], e = cronFormRepeat(val, false)
		case "context_from":
			v[k], e = c.contextRefs(val)
		case "enabled_toolsets":
			if val != nil {
				v[k], e = cronFormList(val, k)
			}
		case "skills", "skill":
			if k == "skills" || v["skills"] == nil {
				opt.ReplaceSkills, e = cronFormList(val, k)
				opt.ClearSkills = len(opt.ReplaceSkills) == 0
			}
		case "enabled", "no_agent", "pinned", "catch_up", "attach_to_session", "wrap_response":
			if _, ok := val.(bool); !ok && val != nil {
				e = fmt.Errorf("%s must be a boolean", k)
			}
		case "prompt", "schedule", "name":
			if _, ok := val.(string); !ok {
				e = fmt.Errorf("%s must be a string", k)
			} else if k == "prompt" {
				e = cron.CheckPrompt(val.(string))
			}
		default:
			if val != nil {
				if _, ok := val.(string); !ok && k != "grace_minutes" {
					e = fmt.Errorf("%s must be a string", k)
				}
			}
		}
		if e != nil {
			return nil, e
		}
	}
	if len(v) == 0 {
		job, e := c.store.Get(id)
		if e != nil {
			return nil, e
		}
		return job.Record()
	}
	return c.store.Edit(id, opt)
}
