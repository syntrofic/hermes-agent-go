package tools

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

const setupCardTimeout = 5 * time.Minute

var onboardingBeatIDs = []string{"next", "name", "theme", "layout", "connectors", "plugins", "tour", "build", "done"}

var onboardingQuestions = map[string]string{
	"name":       "What should I call you?",
	"theme":      "Pick a colour.",
	"layout":     "Which layout?",
	"connectors": "Which apps should I work with?",
	"plugins":    "Want any of these?",
	"tour":       "Want a look around first?",
	"build":      "Know what you'd like me to make?",
}

// OnboardingRunStore stores one run record. The host can replace Record with a
// profile-backed implementation while the in-memory store keeps CLI dispatch
// and tests on the same state machine.
type OnboardingRunStore struct {
	mu     sync.Mutex
	Record map[string]map[string]any
}

func NewOnboardingRunStore() *OnboardingRunStore {
	return &OnboardingRunStore{Record: map[string]map[string]any{}}
}

func (s *OnboardingRunStore) Get(session string) map[string]any {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneOnboardingMap(s.Record[session])
}

func (s *OnboardingRunStore) Put(session string, record map[string]any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Record == nil {
		s.Record = map[string]map[string]any{}
	}
	s.Record[session] = cloneOnboardingMap(record)
}

func cloneOnboardingMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = cloneOnboardingValue(value)
	}
	return out
}

func cloneOnboardingValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneOnboardingMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = cloneOnboardingValue(item)
		}
		return out
	case []string:
		return append([]string(nil), typed...)
	default:
		return value
	}
}

func onboardingStoreFor(env Env) *OnboardingRunStore {
	if env.OnboardingRun != nil {
		return env.OnboardingRun
	}
	if env.State != nil {
		env.State.mu.Lock()
		defer env.State.mu.Unlock()
		if env.State.onboarding == nil {
			env.State.onboarding = NewOnboardingRunStore()
		}
		return env.State.onboarding
	}
	return nil
}

func newOnboardingRecord() map[string]any {
	return map[string]any{
		"phase": "onboarding",
		"beats": map[string]any{
			"name": "pending", "theme": "pending", "layout": "pending", "connectors": "pending",
			"plugins": "pending", "tour": "pending", "build": "pending",
		},
		"picks": map[string]any{
			"name": nil, "accent": nil, "mode": nil, "layout": nil,
			"connected": []any{}, "newly_connected": []any{}, "installed": []any{},
			"tour": nil, "build": nil, "build_options": []any{},
		},
		"waiting": nil, "look_around": "not_offered",
		"facts":      map[string]any{"os": "macos", "plugins": []any{}, "tours": true},
		"started_at": float64(time.Now().UnixNano()) / 1e9,
		"updated_at": float64(time.Now().UnixNano()) / 1e9,
	}
}

func SetupBeat(args map[string]any, env Env) string {
	beat := strings.TrimSpace(argString(args, "beat", ""))
	known := false
	for _, candidate := range onboardingBeatIDs {
		if candidate == beat {
			known = true
			break
		}
	}
	if !known {
		return officialJSON(map[string]any{"error": "beat must be one of: " + strings.Join(onboardingBeatIDs, ", ") + "."})
	}
	store := onboardingStoreFor(env)
	if store == nil || connectionSessionKey(env) == "" {
		return officialJSON(map[string]any{"error": "Onboarding is not running in this chat."})
	}
	session := connectionSessionKey(env)
	record := store.Get(session)
	if record == nil {
		return officialJSON(map[string]any{"error": "Onboarding is not running in this chat."})
	}
	if beat != "next" {
		if result, ok := applyDirectOnboardingBeat(record, beat, args, env); ok {
			store.Put(session, record)
			return officialJSON(result)
		}
	}
	if beat == "next" {
		next := nextOnboardingBeat(record)
		if next == "" {
			if onboardingPhase(record) == "onboarding" {
				return officialJSON(map[string]any{"next": "done", "reminder": "Every beat is settled; after the build is shown and its close card answered, call setup_beat(beat=\"done\")."})
			}
			return officialJSON(map[string]any{"error": "Onboarding is over in this chat; it is a normal chat now."})
		}
		beat = next
	}
	if env.SetupBeatCallback == nil {
		return officialJSON(map[string]any{"error": "setup_beat cards show only in the Hermes desktop app."})
	}
	if beat == "connectors" {
		if result, ok := checkOnboardingSuggestions(record, args); !ok {
			store.Put(session, record)
			return officialJSON(result)
		}
	}
	question := strings.TrimSpace(argString(args, "question", ""))
	if question == "" {
		question = onboardingQuestions[beat]
	}
	shown := showOnboardingBeat(record, beat, env, args)
	store.Put(session, record)
	if result, ok := shown["result"].(map[string]any); ok {
		if text, _ := shown["reminder"].(string); text != "" {
			result["reminder"] = text
		}
		return officialJSON(result)
	}
	reply := env.SetupBeatCallback(map[string]any{
		"beat": beat, "question": question, "card": onboardingCard(record, beat, args),
		"tool_call_id": nonEmptyNil(env.ToolCallID),
	})
	after := store.Get(session)
	if after != nil && onboardingPhase(after) == "skipped" {
		return officialJSON(map[string]any{"skipped_all": true, "reminder": "They ended setup. In one line, say they can ask you anything any time, then stop guiding. The onboarding rules no longer apply; this is a normal chat."})
	}
	wrote := false
	result := answerOnboardingBeat(record, beat, reply, env, &wrote)
	store.Put(session, record)
	if reminder := onboardingReminder(result, record); reminder != "" {
		result["reminder"] = reminder
	}
	if wrote && env.SetupBeatEndTurn != nil {
		env.SetupBeatEndTurn()
	}
	return officialJSON(result)
}

func onboardingPhase(record map[string]any) string {
	phase, _ := record["phase"].(string)
	return phase
}

func onboardingBeats(record map[string]any) map[string]any {
	beats, _ := record["beats"].(map[string]any)
	return beats
}

func onboardingPicks(record map[string]any) map[string]any {
	picks, _ := record["picks"].(map[string]any)
	return picks
}

func onboardingFacts(record map[string]any) map[string]any {
	facts, _ := record["facts"].(map[string]any)
	return facts
}

func nextOnboardingBeat(record map[string]any) string {
	beats := onboardingBeats(record)
	for _, beat := range onboardingBeatIDs[1 : len(onboardingBeatIDs)-1] {
		state, _ := beats[beat].(string)
		if state == "pending" || state == "shown" {
			return beat
		}
	}
	return ""
}

func applyDirectOnboardingBeat(record map[string]any, beat string, args map[string]any, env Env) (map[string]any, bool) {
	if beat == "done" {
		beats := onboardingBeats(record)
		if onboardingPhase(record) != "onboarding" {
			if onboardingPhase(record) == "complete" {
				return map[string]any{"completed": true, "reminder": "Onboarding is complete. Its rules no longer apply; this is a normal chat. Close in one short line: whenever they are stuck, they can just ask."}, true
			}
			return map[string]any{"error": "Onboarding is over in this chat; it is a normal chat now."}, true
		}
		if state, _ := beats["build"].(string); state == "pending" || state == "shown" {
			return map[string]any{
				"error": "Onboarding ends after the first build is shown and its close card is answered. If they want to stop, tell them about the Skip setup button.",
				"next":  onboardingNextField(record),
			}, true
		}
		beats["build"] = "done"
		record["phase"], record["ended_by"], record["waiting"] = "complete", "done", nil
		return map[string]any{"completed": true, "reminder": "Onboarding is complete. Its rules no longer apply; this is a normal chat. Close in one short line: whenever they are stuck, they can just ask."}, true
	}
	if argBool(args, "skip", false) {
		if beat == "done" {
			return map[string]any{"error": "Only the Skip setup button ends onboarding early. Tell the user about it, then continue."}, true
		}
		onboardingBeats(record)[beat] = "skipped"
		record["waiting"] = nil
		notePresentOnboardingPicks(record, beat, onboardingPresent(env, beat))
		result := map[string]any{"recorded": beat, "skipped": true}
		addOnboardingPresent(result, beat, onboardingPresent(env, beat))
		result["next"] = onboardingNextField(record)
		result["reminder"] = "That beat is skipped; take its default and do not ask it again. Next: setup_beat(beat=\"next\")."
		return result, true
	}
	value := strings.TrimSpace(argString(args, "value", ""))
	if value == "" {
		return nil, false
	}
	if beat == "theme" || beat == "layout" {
		return map[string]any{
			"error": fmt.Sprintf("Apply the %s with set_theme; its result settles this beat.", beat),
			"next":  onboardingNextField(record),
		}, true
	}
	values := onboardingAcceptedValues(record, beat)
	if len(values) > 0 && !containsString(values, value) {
		return map[string]any{"error": fmt.Sprintf("value for %s must be one of: %s.", beat, strings.Join(values, ", ")), "next": onboardingNextField(record)}, true
	}
	if beat == "name" && len(value) > 0 {
		onboardingPicks(record)["name"] = value
	} else if beat == "tour" || beat == "build" {
		onboardingPicks(record)[beat] = value
	}
	onboardingBeats(record)[beat] = "done"
	record["waiting"] = nil
	present := onboardingPresent(env, beat)
	notePresentOnboardingPicks(record, beat, present)
	result := map[string]any{"recorded": beat}
	addOnboardingPresent(result, beat, present)
	result["next"] = onboardingNextField(record)
	result["reminder"] = onboardingReminderAfter(record, beat)
	completeOnboardingIfBuilt(record, result)
	return result, true
}

func onboardingAcceptedValues(record map[string]any, beat string) []string {
	switch beat {
	case "layout":
		return []string{"sidebar-left", "terminal-deck"}
	case "tour":
		return []string{"quick", "full", "skip"}
	case "build":
		out := []string{"hermes", "own"}
		if options, ok := onboardingPicks(record)["build_options"].([]any); ok {
			for _, raw := range options {
				if option, ok := raw.(map[string]any); ok {
					if id, _ := option["id"].(string); id != "" {
						out = append(out, id)
					}
				}
			}
		}
		return out
	}
	return nil
}

func onboardingNextField(record map[string]any) string {
	if next := nextOnboardingBeat(record); next != "" {
		return next
	}
	return "done"
}

func showOnboardingBeat(record map[string]any, beat string, env Env, args map[string]any) map[string]any {
	beats := onboardingBeats(record)
	if state, _ := beats[beat].(string); state == "done" || state == "skipped" {
		return map[string]any{
			"result": map[string]any{"error": fmt.Sprintf("The %s was already set by the card or an earlier call. Do not apply it again unless they ask for a change.", beat), "next": onboardingNextField(record)},
		}
	}
	facts := onboardingFacts(record)
	if beat == "plugins" || beat == "tour" {
		enabled := beat == "tour"
		if beat == "plugins" {
			if values, ok := facts["plugins"].([]any); !ok || len(values) == 0 {
				beats[beat] = "skipped"
				return map[string]any{"result": map[string]any{"beat": beat, "skipped": true, "next": onboardingNextField(record)}, "reminder": "That beat is skipped; take its default and do not ask it again."}
			}
		} else if value, ok := facts["tours"].(bool); ok && !value {
			enabled = false
		}
		if !enabled {
			beats[beat] = "skipped"
			return map[string]any{"result": map[string]any{"beat": beat, "skipped": true, "next": onboardingNextField(record)}, "reminder": "That beat is skipped; take its default and do not ask it again."}
		}
	}
	if beat == "build" {
		if message := validateOnboardingBuildOptions(record, args["options"]); message != "" {
			return map[string]any{"result": map[string]any{"error": message}}
		}
	}
	if beat == "connectors" && onboardingLookAround(record) == "not_offered" {
		record["look_around"] = "offered"
		suggest := onboardingSuggestions(args)
		if len(suggest) == 0 {
			return map[string]any{
				"result":   map[string]any{"error": "offer first"},
				"reminder": "The connectors card is not shown yet. Offer once to look around this computer and suggest what to connect. Only on yes, and only installed apps, developer tools, the OS and the hardware; never personal files, documents, browser data or messages without a specific ask. Then show the card with what you suggest. If they say no, show it without suggestions.",
			}
		}
	}
	beats[beat] = "shown"
	record["waiting"] = map[string]any{"beat": beat, "tool_call_id": env.ToolCallID, "since": float64(time.Now().UnixNano()) / 1e9}
	return map[string]any{}
}

func onboardingLookAround(record map[string]any) string {
	value, _ := record["look_around"].(string)
	return value
}

func onboardingSuggestions(args map[string]any) []string {
	values, _ := args["suggest"].([]any)
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range values {
		slug := strings.ToLower(strings.TrimSpace(fmt.Sprint(raw)))
		if slug != "" && slug != "<nil>" && !seen[slug] {
			seen[slug] = true
			out = append(out, slug)
		}
	}
	return out
}

func checkOnboardingSuggestions(record map[string]any, args map[string]any) (map[string]any, bool) {
	wanted := onboardingSuggestions(args)
	if len(wanted) == 0 {
		return nil, false
	}
	client, err := managedClientFor(Env{HermesHome: "", CardSurface: false, Context: nil}, managedConnectionClientFactory)
	if err != nil {
		return nil, false
	}
	rows, err := client.ListConnectors()
	if err != nil {
		return nil, false
	}
	known := map[string]bool{}
	for _, row := range rows {
		known[strings.ToLower(row.Connector)] = true
	}
	unlisted := []string{}
	for _, slug := range wanted {
		if !known[slug] {
			unlisted = append(unlisted, slug)
		}
	}
	if len(unlisted) == 0 {
		return nil, false
	}
	listed := make([]string, 0, len(known))
	for slug := range known {
		listed = append(listed, slug)
	}
	sort.Strings(listed)
	return map[string]any{
		"error":    "not connectors here",
		"reminder": fmt.Sprintf("No card shown: %s cannot be connected here. Do not mention them as connections. Suggest only connectors from this list, by these slugs: %s. Then call setup_beat(beat=\"connectors\", suggest=[...]) again, or without suggest when none fits.", strings.Join(unlisted, ", "), strings.Join(listed, ", ")),
	}, true
}

func validateOnboardingBuildOptions(record map[string]any, raw any) string {
	options, ok := raw.([]any)
	if !ok || len(options) == 0 {
		if existing, _ := onboardingPicks(record)["build_options"].([]any); len(existing) > 0 {
			return ""
		}
		return "options is required. Call setup_beat(beat=\"build\", options=[{\"id\": ..., \"label\": ...}]) with up to 4 of these ids: notes, explain, youtube, watch, site, repo."
	}
	if len(options) > 4 {
		return "pick at most 4. Call setup_beat(beat=\"build\", options=[{\"id\": ..., \"label\": ...}]) with up to 4 of these ids: notes, explain, youtube, watch, site, repo."
	}
	eligible := map[string]bool{"notes": true, "explain": true, "youtube": true, "watch": true, "site": true, "repo": true}
	picks := onboardingPicks(record)
	if len(onboardingStringSlice(picks["connected"])) > 0 {
		eligible["brief"], eligible["week"] = true, true
	}
	if facts := onboardingFacts(record); facts["os"] == "macos" {
		eligible["mac"] = true
	}
	for _, rawPlugin := range onboardingStringSlice(picks["installed"]) {
		switch rawPlugin {
		case "nvidia-app":
			eligible["games"] = true
		case "nvidia-broadcast":
			eligible["broadcast"] = true
		case "blender":
			eligible["blender"] = true
		}
	}
	seen := map[string]bool{}
	for _, rawOption := range options {
		option, ok := rawOption.(map[string]any)
		if !ok {
			return "each option is {\"id\": ..., \"label\": ...}"
		}
		id, _ := option["id"].(string)
		label, _ := option["label"].(string)
		if id == "hermes" {
			return "hermes is added last by itself; do not pick it"
		}
		if !eligible[id] {
			return fmt.Sprintf("%q is not an eligible id", id)
		}
		if seen[id] {
			return fmt.Sprintf("%q is picked twice", id)
		}
		seen[id] = true
		if strings.TrimSpace(label) == "" {
			return fmt.Sprintf("the label for %s is empty", id)
		}
		if !validCatalogLabel(label) {
			return fmt.Sprintf("%q is longer than 32 characters; shorten it", label)
		}
	}
	normalized := []any{}
	for _, rawOption := range options {
		option := rawOption.(map[string]any)
		normalized = append(normalized, map[string]any{"id": option["id"], "label": strings.TrimSpace(argString(option, "label", ""))})
	}
	picks["build_options"] = normalized
	return ""
}

func onboardingCard(record map[string]any, beat string, args map[string]any) map[string]any {
	switch beat {
	case "name":
		return map[string]any{}
	case "theme":
		return map[string]any{"picker": "accent"}
	case "layout":
		return map[string]any{"options": []any{map[string]any{"id": "sidebar-left", "label": "Basic"}, map[string]any{"id": "terminal-deck", "label": "Elite"}}}
	case "connectors":
		return map[string]any{"suggested": onboardingSuggestions(args)}
	case "plugins":
		plugins := []any{}
		facts := onboardingFacts(record)
		if rows, ok := facts["plugins"].([]any); ok {
			for _, row := range rows {
				plugins = append(plugins, row)
				if len(plugins) == 5 {
					break
				}
			}
		}
		return map[string]any{"plugins": plugins}
	case "tour":
		return map[string]any{"options": []any{
			map[string]any{"id": "quick", "label": "Quick tour"},
			map[string]any{"id": "full", "label": "Show me everything"},
			map[string]any{"id": "skip", "label": "Skip, let's build something"},
		}}
	case "build":
		options := []any{}
		if chosen, ok := onboardingPicks(record)["build_options"].([]any); ok {
			options = append(options, chosen...)
		}
		options = append(options, map[string]any{"id": "hermes", "label": "Explain how Hermes works"})
		return map[string]any{"options": options}
	}
	return map[string]any{}
}

func answerOnboardingBeat(record map[string]any, beat string, reply map[string]any, env Env, wrote *bool) map[string]any {
	if reply == nil {
		reply = map[string]any{}
	}
	record["waiting"] = nil
	if said, ok := reply["said"].(string); ok && strings.TrimSpace(said) != "" && beat == "name" {
		said = strings.TrimSpace(said)
		onboardingPicks(record)["name"] = said
		onboardingBeats(record)[beat] = "done"
		result := map[string]any{"beat": beat, "answer": map[string]any{"name": said}, "said": said, "next": onboardingNextField(record)}
		result["reminder"] = onboardingReminderAfter(record, beat)
		completeOnboardingIfBuilt(record, result)
		return result
	}
	if reply["wrote_instead"] == true {
		*wrote = true
		present := onboardingPresent(env, beat)
		notePresentOnboardingPicks(record, beat, present)
		result := map[string]any{"beat": beat, "wrote_instead": true}
		addOnboardingPresent(result, beat, present)
		result["reminder"] = fmt.Sprintf("The %s card closed unanswered: they wrote a message instead. It comes next as their own turn; write nothing until it does.", beat)
		return result
	}
	answer, _ := reply["answer"].(map[string]any)
	if len(answer) == 0 {
		present := onboardingPresent(env, beat)
		notePresentOnboardingPicks(record, beat, present)
		result := map[string]any{"beat": beat, "timed_out": true}
		addOnboardingPresent(result, beat, present)
		result["reminder"] = fmt.Sprintf("The %s card closed without an answer. If a message from them comes next, answer it first. Otherwise say one short line that they can pick up whenever they are back, then stop. When they return, bring it back with setup_beat(beat=%q).", beat, beat)
		return result
	}
	if !validOnboardingAnswer(record, beat, answer) {
		return map[string]any{"beat": beat, "error": fmt.Sprintf("The card sent an answer this beat does not accept. Bring it back with setup_beat(beat=%q).", beat)}
	}
	for key, value := range answer {
		if key == "label" {
			continue
		}
		onboardingPicks(record)[key] = cloneOnboardingValue(value)
	}
	onboardingBeats(record)[beat] = "done"
	result := map[string]any{"beat": beat, "answer": answer, "next": onboardingNextField(record)}
	result["reminder"] = onboardingReminderAfter(record, beat)
	completeOnboardingIfBuilt(record, result)
	return result
}

func validOnboardingAnswer(record map[string]any, beat string, answer map[string]any) bool {
	if label, present := answer["label"]; present {
		if _, ok := label.(string); !ok {
			return false
		}
	}
	allowed := map[string]bool{}
	switch beat {
	case "name":
		allowed["name"] = true
		value, _ := answer["name"].(string)
		return strings.TrimSpace(value) != ""
	case "theme":
		allowed["accent"], allowed["mode"] = true, true
	case "layout":
		allowed["layout"] = true
		value, _ := answer["layout"].(string)
		return value == "sidebar-left" || value == "terminal-deck"
	case "connectors":
		allowed["connected"], allowed["newly_connected"] = true, true
	case "plugins":
		allowed["installed"] = true
	case "tour":
		allowed["tour"] = true
		value, _ := answer["tour"].(string)
		return containsString([]string{"quick", "full", "skip"}, value)
	case "build":
		allowed["build"] = true
		value, _ := answer["build"].(string)
		return containsString(onboardingAcceptedValues(record, beat), value)
	}
	if len(answer) == 0 {
		return false
	}
	for key, value := range answer {
		if key == "label" {
			continue
		}
		if !allowed[key] {
			return false
		}
		if beat == "connectors" || beat == "plugins" {
			if _, ok := value.([]any); !ok {
				return false
			}
		}
	}
	return true
}

func onboardingPresent(env Env, beat string) map[string]any {
	switch beat {
	case "connectors":
		client, err := managedClientFor(env, managedConnectionClientFactory)
		if err != nil {
			return nil
		}
		rows, err := client.ListConnectors()
		if err != nil {
			return nil
		}
		connected := []string{}
		for _, row := range rows {
			if row.Connected {
				connected = append(connected, strings.ToLower(row.Connector))
			}
		}
		sort.Strings(connected)
		return map[string]any{"connected": connected}
	case "plugins":
		return map[string]any{"installed": onboardingInstalledPlugins(env)}
	}
	return nil
}

func onboardingInstalledPlugins(env Env) []string {
	installed := installedCatalogPlugins(connectionProfileHome(env))
	out := []string{}
	for _, entry := range pluginsForOnboarding(connectionProfileHome(env)) {
		if installed[entry.Name] {
			out = append(out, entry.Name)
		}
	}
	sort.Strings(out)
	return out
}

func pluginsForOnboarding(home string) []plugins.CatalogEntry {
	all := plugins.LoadCatalogLive(home)
	out := make([]plugins.CatalogEntry, 0, len(all))
	for _, entry := range all {
		if entry.Onboarding && plugins.CatalogPlatformError(entry) == "" {
			out = append(out, entry)
		}
	}
	return out
}

func notePresentOnboardingPicks(record map[string]any, beat string, present map[string]any) {
	if present == nil {
		return
	}
	for key, value := range present {
		switch key {
		case "connected", "newly_connected":
			if beat == "connectors" {
				onboardingPicks(record)[key] = value
			}
		case "installed":
			if beat == "plugins" {
				onboardingPicks(record)[key] = value
			}
		}
	}
}

func addOnboardingPresent(result map[string]any, beat string, present map[string]any) {
	if present == nil {
		return
	}
	for key, value := range present {
		if beat == "connectors" && (key == "connected" || key == "newly_connected") || beat == "plugins" && key == "installed" {
			result[key] = value
		}
	}
}

func onboardingStringSlice(value any) []string {
	switch values := value.(type) {
	case []string:
		return values
	case []any:
		out := make([]string, 0, len(values))
		for _, raw := range values {
			if text, ok := raw.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	return nil
}

func onboardingReminder(result map[string]any, record map[string]any) string {
	if text, _ := result["reminder"].(string); text != "" {
		return text
	}
	beat, _ := result["beat"].(string)
	if beat != "" {
		return onboardingReminderAfter(record, beat)
	}
	return ""
}

func onboardingReminderAfter(record map[string]any, beat string) string {
	picks := onboardingPicks(record)
	switch beat {
	case "name":
		return fmt.Sprintf("They go by %v. Greet them by name in a few words. Next: setup_beat(beat=\"next\").", picks["name"])
	case "theme":
		return fmt.Sprintf("Accent %v is on, already applied. Do not call set_theme for it again. Next: setup_beat(beat=\"next\").", firstNonEmpty(argString(picks, "accent", ""), "Nous blue"))
	case "layout":
		label := map[string]string{"sidebar-left": "Basic", "terminal-deck": "Elite"}[argString(picks, "layout", "")]
		return fmt.Sprintf("Layout %s is on, already applied. Do not call set_theme for it again. Next: setup_beat(beat=\"next\").", firstNonEmpty(label, argString(picks, "layout", "")))
	case "connectors":
		return fmt.Sprintf("Connected: %s; newly connected: %s. Next: setup_beat(beat=\"next\").", strings.Join(onboardingStringSlice(picks["connected"]), ", "), strings.Join(onboardingStringSlice(picks["newly_connected"]), ", "))
	case "plugins":
		return fmt.Sprintf("Installed plugins: %s. Next: setup_beat(beat=\"next\").", strings.Join(onboardingStringSlice(picks["installed"]), ", "))
	case "tour":
		switch argString(picks, "tour", "") {
		case "quick", "full":
			return fmt.Sprintf("The %s tour is already running; do not start it again. Next: setup_beat(beat=\"next\").", picks["tour"])
		case "skip":
			return "No tour. In this same turn, show the build card."
		}
	}
	return ""
}

func completeOnboardingIfBuilt(record map[string]any, result map[string]any) {
	if onboardingPhase(record) == "onboarding" && onboardingBeats(record)["build"] == "done" {
		record["phase"], record["ended_by"], record["waiting"] = "complete", "done", nil
		result["completed"] = true
	}
}
