package server

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

//go:embed cron_blueprints.json
var cronBlueprintData []byte

type cronBlueprint struct {
	Entry                     map[string]any
	Schedule, Prompt, Deliver string
	Skills                    []string
}
type cronCatalog struct {
	Blueprints     []cronBlueprint
	Platforms      []struct{ Name, Key string }
	Weekdays, Days map[string]string
}

func readCronCatalog() cronCatalog {
	var catalog cronCatalog
	if err := json.Unmarshal(cronBlueprintData, &catalog); err != nil {
		panic(err)
	}
	return catalog
}
func (cat cronCatalog) targets(scope dashboardScope) []map[string]any {
	out := []map[string]any{{"id": "local", "name": "Local (save only)", "home_target_set": true, "home_env_var": nil}}
	env := map[string]string{}
	if p := filepath.Join(scope.Home, ".env"); dashboardFileAllowed(p) {
		env = dotenv.ParseFile(p)
	}
	var cfg *pyval.Map
	if p := filepath.Join(scope.Home, "config.yaml"); dashboardFileAllowed(p) {
		cfg, _ = config.LoadUser(p)
	}
	lookup := func(k string) (string, bool) {
		v, ok := env[k]
		if !ok && scope.Home == servingScope().Home {
			return config.GetEnvValue(k)
		}
		return v, ok
	}
	enabled := map[string]bool{}
	for _, p := range gateway.ConfiguredPlatformsAt(cfg, lookup) {
		enabled[p.Name] = p.Configured
	}
	for _, p := range cat.Platforms {
		if !enabled[p.Name] {
			continue
		}
		target, _ := lookup(p.Key)
		name := strings.Split(p.Name, "_")
		for i, w := range name {
			if len(w) > 0 {
				name[i] = strings.ToUpper(w[:1]) + w[1:]
			}
		}
		out = append(out, map[string]any{"id": p.Name, "name": strings.Join(name, " "), "home_target_set": strings.TrimSpace(target) != "", "home_env_var": p.Key})
	}
	scopes, _, _ := dashboardTargets("all")
	for _, p := range scopes {
		out = append(out, map[string]any{"id": "bot-chat:" + p.Name, "name": "Bot Chat (" + p.Name + ")", "home_target_set": true, "home_env_var": nil})
	}
	return out
}

var cronSlotExpr = regexp.MustCompile(`\{(\w+)\}`)
var cronClockExpr = regexp.MustCompile(`^([01]?\d|2[0-3]):([0-5]\d)$`)

func cronSlotText(v any) string {
	if x, ok := v.(float64); ok {
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return pyval.Str(v)
}
func (cat cronCatalog) fill(b cronBlueprint, inputs map[string]any) (cronCreateForm, error) {
	var out cronCreateForm
	slots := b.Entry["fields"].([]any)
	known := []string{}
	for _, field := range slots {
		known = append(known, kbText(field.(map[string]any)["name"]))
	}
	bad := []string{}
	for name := range inputs {
		if !slices.Contains(known, name) {
			bad = append(bad, name)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		suffix := ""
		if len(bad) > 1 {
			suffix = "s"
		}
		return out, fmt.Errorf("unknown slot%s: %s — valid: %s", suffix, strings.Join(bad, ", "), strings.Join(known, ", "))
	}
	values := map[string]string{}
	for i, field := range slots {
		slot := field.(map[string]any)
		name := known[i]
		raw, ok := inputs[name]
		if !ok {
			raw = slot["default"]
		}
		if raw == nil || raw == "" {
			if slot["optional"] == true {
				continue
			}
			return out, fmt.Errorf("missing required value: %s (%s)", name, slot["label"])
		}
		text := cronSlotText(raw)
		if slot["type"] == "enum" && slot["strict"] == true {
			var choices []string
			for _, v := range slot["options"].([]any) {
				choices = append(choices, cronSlotText(v))
			}
			if len(choices) > 0 && !slices.Contains(choices, text) {
				return out, fmt.Errorf("%s=%s not allowed — one of %s", name, pyval.Repr(raw), strings.Join(choices, ", "))
			}
		}
		values[name] = text
	}
	schedule := b.Schedule
	params := map[string]string{}
	for k, v := range values {
		params[k] = v
	}
	if override := values["schedule"]; override != "" {
		schedule = override
	} else {
		if strings.Contains(schedule, "{minute}") || strings.Contains(schedule, "{hour}") {
			clock := values["time"]
			if clock == "" {
				return out, fmt.Errorf("a time is required")
			}
			m := cronClockExpr.FindStringSubmatch(strings.TrimSpace(clock))
			if m == nil {
				return out, fmt.Errorf("invalid time %s — use HH:MM (24h)", pyval.Repr(clock))
			}
			params["hour"], params["minute"] = strings.TrimPrefix(m[1], "0"), strings.TrimPrefix(m[2], "0")
			if params["hour"] == "" {
				params["hour"] = "0"
			}
		}
		if strings.Contains(schedule, "{dow}") {
			params["dow"] = "*"
			if preset, ok := values["recurrence"]; ok {
				preset = strings.ToLower(preset)
				if params["dow"] = cat.Weekdays[preset]; params["dow"] == "" {
					return out, fmt.Errorf("unknown recurrence %s — one of everyday, weekdays, weekends", pyval.Repr(preset))
				}
			} else if day, ok := values["day"]; ok {
				day = strings.ToLower(day)
				if params["dow"] = cat.Days[day]; params["dow"] == "" {
					return out, fmt.Errorf("unknown day %s", pyval.Repr(day))
				}
			}
		}
		if strings.Contains(schedule, "{interval_min}") {
			text := strings.TrimSpace(values["interval_min"])
			n, e := strconv.Atoi(text)
			if e != nil || n <= 0 || strings.HasPrefix(text, "+") {
				return out, fmt.Errorf("invalid interval %s — minutes as a positive integer", pyval.Repr(text))
			}
			params["interval_min"] = text
		}
		schedule = cronSlotExpr.ReplaceAllStringFunc(schedule, func(k string) string { return params[k[1:len(k)-1]] })
	}
	prompt := cronSlotExpr.ReplaceAllStringFunc(b.Prompt, func(k string) string { return values[k[1:len(k)-1]] })
	deliver := values["deliver"]
	if deliver == "" {
		deliver = b.Deliver
	}
	return cronCreateForm{Prompt: prompt, Schedule: &schedule, Name: kbText(b.Entry["title"]), Skills: b.Skills, Deliver: deliver}, nil
}

func (s *Server) dashboardCronCatalog(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	name := r.URL.Query().Get("profile")
	if r.Method == "POST" && name == "" {
		name = "default"
	}
	scope, code, p := resolveDashboardProfile(name, false)
	if code != 0 {
		writeJSON(w, code, p)
		return
	}
	cat := readCronCatalog()
	if r.Method == "POST" {
		var body struct {
			Blueprint *string
			Values    map[string]any
		}
		if !dashboardJSON(w, r, &body) {
			return
		}
		if body.Blueprint == nil {
			dashboardFailure(w, 422, "blueprint is required")
			return
		}
		for _, b := range cat.Blueprints {
			if b.Entry["key"] != *body.Blueprint {
				continue
			}
			form, e := cat.fill(b, body.Values)
			if e != nil {
				dashboardFailure(w, 422, e.Error())
				return
			}
			c, e := openDashboardCron(scope)
			if e != nil {
				dashboardFailure(w, 400, e.Error())
				return
			}
			job, e := c.create(form)
			c.send(w, job, e)
			return
		}
		dashboardFailure(w, 404, "Unknown blueprint: "+*body.Blueprint)
		return
	}
	targets := cat.targets(scope)
	if strings.HasSuffix(r.URL.Path, "/delivery-targets") {
		writeJSON(w, 200, map[string]any{"targets": targets})
		return
	}
	options := []string{"origin"}
	for _, t := range targets {
		options = append(options, t["id"].(string))
	}
	rows := []map[string]any{}
	for _, b := range cat.Blueprints {
		for _, v := range b.Entry["fields"].([]any) {
			f := v.(map[string]any)
			if f["name"] == "deliver" {
				f["options"] = options
			}
		}
		rows = append(rows, b.Entry)
	}
	writeJSON(w, 200, map[string]any{"blueprints": rows})
}
