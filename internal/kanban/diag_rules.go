package kanban

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// ComputeTaskDiagnostics is official compute_task_diagnostics for the shipped rules.
// Boot-witness `|` fingerprint equality vs /proc start-time compare stays leftover
// (unverifiable fingerprints do not suppress stale_running).
func ComputeTaskDiagnostics(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig, graph *TaskGraph) []Diagnostic {
	if cfg == nil {
		cfg = DiagConfig{}
	}
	merged := DefaultDiagConfig()
	for k, v := range cfg {
		merged[k] = v
	}
	if graph != nil {
		merged["_graph"] = graph
	}
	if !hasExplicitThreshold(cfg) {
		if fl, ok := cfg["failure_limit"]; ok {
			merged["failure_threshold"] = positiveInt(fl, 2)
		}
	}
	var out []Diagnostic
	for _, rule := range []func(DiagTask, []ShowEvent, []ShowRun, int64, DiagConfig) []Diagnostic{
		ruleHallucinatedCards,
		ruleTriageAuxUnavailable,
		ruleProsePhantomRefs,
		ruleRepeatedFailures,
		ruleRepeatedCrashes,
		ruleReviewDependencyDeadlock,
		ruleRunningWithOpenParents,
		ruleStuckInBlocked,
		ruleBlockUnblockCycling,
		ruleStrandedInReady,
		ruleStaleRunning,
	} {
		func() {
			defer func() { recover() }()
			out = append(out, rule(task, events, runs, now, merged)...)
		}()
	}
	sevIdx := map[string]int{"warning": 0, "error": 1, "critical": 2}
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := sevIdx[out[i].Severity], sevIdx[out[j].Severity]
		if si != sj {
			return si > sj
		}
		return out[i].LastSeenAt > out[j].LastSeenAt
	})
	return out
}

func hasExplicitThreshold(cfg DiagConfig) bool {
	_, a := cfg["failure_threshold"]
	_, b := cfg["spawn_failure_threshold"]
	return a || b
}

func positiveInt(v any, def int) int {
	switch x := v.(type) {
	case int:
		if x >= 1 {
			return x
		}
	case int64:
		if x >= 1 {
			return int(x)
		}
	case float64:
		if int(x) >= 1 {
			return int(x)
		}
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err == nil && n >= 1 {
			return n
		}
	}
	return def
}

func cfgFloat(cfg DiagConfig, key string, def float64) float64 {
	v, ok := cfg[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		f, err := strconv.ParseFloat(x, 64)
		if err == nil {
			return f
		}
	}
	return def
}

func failureThreshold(cfg DiagConfig) int {
	if v, ok := cfg["failure_threshold"]; ok {
		return positiveInt(v, 3)
	}
	if v, ok := cfg["spawn_failure_threshold"]; ok {
		return positiveInt(v, 3)
	}
	return 3
}

func eventKind(e ShowEvent) string { return e.Kind }

func eventTS(e ShowEvent) int64 {
	if e.CreatedAt == nil {
		return 0
	}
	return *e.CreatedAt
}

func parsePayload(e ShowEvent) map[string]any {
	if e.Payload == nil {
		return map[string]any{}
	}
	if m, ok := e.Payload.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func latestEventTS(events []ShowEvent, kinds map[string]bool) int64 {
	var max int64
	for _, e := range events {
		if kinds[eventKind(e)] {
			if ts := eventTS(e); ts > max {
				max = ts
			}
		}
	}
	return max
}

func activeHallucinationEvents(events []ShowEvent, kind string) []ShowEvent {
	var active []ShowEvent
	for _, e := range events {
		k := eventKind(e)
		if k == "completed" || k == "edited" {
			active = nil
		} else if k == kind {
			active = append(active, e)
		}
	}
	return active
}

func uniquePayloadIDs(hits []ShowEvent, key string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range hits {
		raw, _ := parsePayload(e)[key]
		list, _ := raw.([]any)
		for _, x := range list {
			s := fmt.Sprint(x)
			if s == "" || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func cliHint(label, command string, suggested bool) DiagnosticAction {
	return DiagnosticAction{Kind: "cli_hint", Label: label, Payload: map[string]any{"command": command}, Suggested: suggested}
}

func logHint(taskID string) DiagnosticAction {
	cmd := "hermes kanban log " + taskID
	return cliHint("Check logs: "+cmd, cmd, true)
}

func genericRecovery(task DiagTask, running bool) []DiagnosticAction {
	var out []DiagnosticAction
	if running {
		out = append(out, DiagnosticAction{Kind: "reclaim", Label: "Reclaim task", Payload: map[string]any{}})
	}
	out = append(out, DiagnosticAction{Kind: "reassign", Label: "Reassign to different profile", Payload: map[string]any{"reclaim_first": running}})
	return out
}

func errorSnippet(last any) string {
	if last == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprint(last))
	if s == "" {
		return ""
	}
	if len(s) > 500 {
		return s[:500] + "…"
	}
	return s
}

func runsNewestFirst(runs []ShowRun) []ShowRun {
	out := append([]ShowRun(nil), runs...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func latestGaveUpTerminal(events []ShowEvent) bool {
	for i := len(events) - 1; i >= 0; i-- {
		k := eventKind(events[i])
		if k == "gave_up" {
			return parsePayload(events[i])["terminal_provider"] == true
		}
		if k == "unblocked" || k == "promoted" || k == "completed" || k == "claimed" {
			return false
		}
	}
	return false
}

func ruleHallucinatedCards(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	hits := activeHallucinationEvents(events, "completion_blocked_hallucination")
	if len(hits) == 0 {
		return nil
	}
	actions := []DiagnosticAction{{Kind: "comment", Label: "Add a comment explaining what to do", Payload: map[string]any{}, Suggested: false}}
	actions = append(actions, genericRecovery(task, task.Status == "running")...)
	return []Diagnostic{{
		Kind: "hallucinated_cards", Severity: "error",
		Title: "Worker claimed cards that don't exist",
		Detail: "The completing worker declared created_cards that either didn't exist or weren't " +
			"created by its profile. The completion was blocked and the task stayed in its prior " +
			"state. Usually means the worker hallucinated ids instead of capturing return values " +
			"from kanban_create.",
		Actions: actions, FirstSeenAt: eventTS(hits[0]), LastSeenAt: eventTS(hits[len(hits)-1]), Count: len(hits),
		Data: map[string]any{"phantom_ids": uniquePayloadIDs(hits, "phantom_cards")},
	}}
}

func ruleProsePhantomRefs(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	hits := activeHallucinationEvents(events, "suspected_hallucinated_references")
	if len(hits) == 0 {
		return nil
	}
	return []Diagnostic{{
		Kind: "prose_phantom_refs", Severity: "warning",
		Title: "Completion summary references unknown task ids",
		Detail: "The completion summary mentions task ids that don't resolve in this board's database. " +
			"The completion itself succeeded, but downstream consumers parsing the summary may be " +
			"pointed at cards that never existed.",
		Actions:     genericRecovery(task, task.Status == "running"),
		FirstSeenAt: eventTS(hits[0]), LastSeenAt: eventTS(hits[len(hits)-1]), Count: len(hits),
		Data: map[string]any{"phantom_refs": uniquePayloadIDs(hits, "phantom_refs")},
	}}
}

var outcomeLabels = map[string]string{"spawn_failed": "spawn", "timed_out": "timeout", "crashed": "crash"}

func ruleRepeatedFailures(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	if task.Status == "done" || task.Status == "archived" || task.Status == "running" {
		return nil
	}
	threshold := positiveInt(failureThreshold(cfg), 3)
	failureLimit := positiveInt(cfg["failure_limit"], threshold)
	failures := task.ConsecutiveFailures
	if failures == 0 && task.SpawnFailures != 0 {
		failures = task.SpawnFailures
	}
	terminal := latestGaveUpTerminal(events)
	if !terminal && failures < threshold {
		return nil
	}
	lastErr := task.LastFailureError
	if lastErr == nil {
		lastErr = task.LastSpawnError
	}
	var mostRecentOutcome *string
	for _, r := range runsNewestFirst(runs) {
		if r.Outcome == nil {
			continue
		}
		oc := *r.Outcome
		if oc == "spawn_failed" || oc == "timed_out" || oc == "crashed" {
			mostRecentOutcome = &oc
			break
		}
	}
	var actions []DiagnosticAction
	assignee := ""
	if task.Assignee != nil {
		assignee = *task.Assignee
	}
	if mostRecentOutcome != nil && *mostRecentOutcome == "spawn_failed" && assignee != "" && assignee != "default" {
		doctor, auth := "hermes -p "+assignee+" doctor", "hermes -p "+assignee+" auth"
		actions = append(actions, cliHint("Verify profile: "+doctor, doctor, true))
		actions = append(actions, cliHint("Fix profile auth: "+auth, auth, false))
	} else if mostRecentOutcome != nil && (*mostRecentOutcome == "timed_out" || *mostRecentOutcome == "crashed") {
		if task.ID != "" {
			actions = append(actions, logHint(task.ID))
		}
	}
	actions = append(actions, genericRecovery(task, task.Status == "running")...)
	severity := "error"
	if failures >= threshold*2 {
		severity = "critical"
	}
	errSnip := errorSnippet(nil)
	if lastErr != nil {
		errSnip = errorSnippet(*lastErr)
	}
	outcomeLabel := "failure"
	if mostRecentOutcome != nil {
		if l, ok := outcomeLabels[*mostRecentOutcome]; ok {
			outcomeLabel = l
		}
	}
	var title, detail string
	if terminal {
		title = "Provider rejected this profile's credential or model — blocked after one attempt"
		detail = fmt.Sprintf("The worker's provider call failed with an error a retry cannot fix (revoked or invalid "+
			"API key, model not found), so the dispatcher blocked the task instead of spending the "+
			"%d-attempt retry budget on it. Full last error:\n\n%s\n\n"+
			"Fix the assignee profile's provider credentials/model, then unblock the task.", failureLimit, errSnip)
	} else if errSnip != "" {
		first := strings.SplitN(errSnip, "\n", 2)[0]
		if len(first) > 160 {
			first = first[:160]
		}
		title = fmt.Sprintf("Agent %s x%d: %s", outcomeLabel, failures, first)
		detail = fmt.Sprintf("This task has failed %d times in a row (most recent: %s). Full "+
			"last error:\n\n%s\n\nThe dispatcher circuit breaker is configured for "+
			"%d consecutive non-success attempts. Fix the root cause and reclaim or "+
			"unblock the task to retry.", failures, outcomeLabel, errSnip, failureLimit)
	} else {
		title = fmt.Sprintf("Agent %s x%d (no error recorded)", outcomeLabel, failures)
		detail = fmt.Sprintf("This task has failed %d times in a row (most recent: %s) but no "+
			"error text was captured. Check the suggested command or the worker log.", failures, outcomeLabel)
	}
	var mro any
	if mostRecentOutcome != nil {
		mro = *mostRecentOutcome
	}
	var last any
	if lastErr != nil {
		last = *lastErr
	}
	return []Diagnostic{{
		Kind: "repeated_failures", Severity: severity, Title: title, Detail: detail, Actions: actions,
		FirstSeenAt: now, LastSeenAt: now, Count: failures,
		Data: map[string]any{
			"consecutive_failures": failures, "most_recent_outcome": mro, "last_error": last,
			"failure_threshold": threshold, "failure_limit": failureLimit,
		},
	}}
}

func ruleRepeatedCrashes(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	if task.Status == "done" || task.Status == "archived" || task.Status == "running" {
		return nil
	}
	if task.ConsecutiveFailures >= failureThreshold(cfg) {
		return nil
	}
	threshold := positiveInt(cfg["crash_threshold"], 2)
	consecutive := 0
	var lastErr *string
	for _, r := range runsNewestFirst(runs) {
		oc := ""
		if r.Outcome != nil {
			oc = *r.Outcome
		}
		if oc == "crashed" {
			consecutive++
			if lastErr == nil {
				lastErr = r.Error
			}
		} else if oc == "completed" || oc == "reclaimed" {
			break
		}
	}
	if consecutive < threshold {
		return nil
	}
	var actions []DiagnosticAction
	if task.ID != "" {
		actions = append(actions, logHint(task.ID))
	}
	actions = append(actions, genericRecovery(task, task.Status == "running")...)
	severity := "error"
	if consecutive >= threshold*2 {
		severity = "critical"
	}
	errSnip := ""
	if lastErr != nil {
		errSnip = errorSnippet(*lastErr)
	}
	var title, detail string
	if errSnip != "" {
		first := strings.SplitN(errSnip, "\n", 2)[0]
		if len(first) > 160 {
			first = first[:160]
		}
		title = fmt.Sprintf("Agent crashed %dx: %s", consecutive, first)
		detail = fmt.Sprintf("The last %d runs ended with outcome=crashed. Full last error:\n\n%s", consecutive, errSnip)
	} else {
		title = fmt.Sprintf("Agent crashed %dx (no error recorded)", consecutive)
		detail = fmt.Sprintf("The last %d runs ended with outcome=crashed but no error text was captured. Check the worker log for more.", consecutive)
	}
	var last any
	if lastErr != nil {
		last = *lastErr
	}
	return []Diagnostic{{
		Kind: "repeated_crashes", Severity: severity, Title: title, Detail: detail, Actions: actions,
		FirstSeenAt: now, LastSeenAt: now, Count: consecutive,
		Data: map[string]any{"consecutive_crashes": consecutive, "last_error": last},
	}}
}

func ruleReviewDependencyDeadlock(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	if task.Status != "blocked" {
		return nil
	}
	var latest *ShowEvent
	for i := len(events) - 1; i >= 0; i-- {
		if eventKind(events[i]) == "blocked" {
			latest = &events[i]
			break
		}
	}
	if latest == nil {
		return nil
	}
	reason := strings.TrimSpace(fmt.Sprint(parsePayload(*latest)["reason"]))
	if !strings.HasPrefix(strings.ToLower(reason), "review-required:") {
		return nil
	}
	g, _ := cfg["_graph"].(*TaskGraph)
	if g == nil {
		return nil
	}
	var waiting []GraphNode
	for _, c := range g.Children {
		if c.Status == "todo" {
			waiting = append(waiting, c)
		}
	}
	if len(waiting) == 0 {
		return nil
	}
	var childIDs []string
	for _, c := range waiting {
		if c.ID != "" {
			childIDs = append(childIDs, c.ID)
		}
	}
	var actions []DiagnosticAction
	if task.ID != "" {
		actions = append(actions, cliHint("Complete the finished implementation phase", "hermes kanban complete "+task.ID, true))
		if len(childIDs) > 0 {
			actions = append(actions, cliHint("Or unlink the incorrectly gated reviewer", "hermes kanban unlink "+task.ID+" "+childIDs[0], false))
		}
	}
	blockedAt := eventTS(*latest)
	if blockedAt == 0 {
		blockedAt = now
	}
	return []Diagnostic{{
		Kind: "review_dependency_deadlock", Severity: "error",
		Title: fmt.Sprintf("Review handoff blocks %d dependent task(s)", len(childIDs)),
		Detail: "This implementation is sticky-blocked for review while its downstream task(s) require " +
			"the implementation to be done or archived before they can run. Complete the finished " +
			"phase, unlink the incorrect dependency, or migrate this workflow to the first-class " +
			"review lifecycle.",
		Actions: actions, FirstSeenAt: blockedAt, LastSeenAt: blockedAt, Count: len(childIDs),
		Data: map[string]any{"blocked_parent_id": task.ID, "waiting_child_ids": childIDs, "block_reason": reason},
	}}
}

func ruleRunningWithOpenParents(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	if task.Status != "running" {
		return nil
	}
	g, _ := cfg["_graph"].(*TaskGraph)
	if g == nil {
		return nil
	}
	var openParents []GraphNode
	for _, p := range g.Parents {
		if p.ID != "" && p.Status != "done" && p.Status != "archived" {
			openParents = append(openParents, p)
		}
	}
	if len(openParents) == 0 {
		return nil
	}
	var parentIDs []string
	openData := make([]any, 0, len(openParents))
	for _, p := range openParents {
		parentIDs = append(parentIDs, p.ID)
		openData = append(openData, map[string]any{"id": p.ID, "status": p.Status})
	}
	seenAt := now
	if task.StartedAt != nil && *task.StartedAt != 0 {
		seenAt = *task.StartedAt
	}
	var actions []DiagnosticAction
	if len(parentIDs) > 0 {
		actions = append(actions, cliHint("Unlink the parent that should not gate this run", "hermes kanban unlink "+parentIDs[0]+" "+task.ID, false))
	}
	return []Diagnostic{{
		Kind: "running_with_open_parents", Severity: "warning",
		Title: fmt.Sprintf("Running while %d parent(s) are not done", len(parentIDs)),
		Detail: "This card is running concurrently with a parent it declares a dependency on, so the " +
			"parent's work is not serialised ahead of it and completion will be refused until every " +
			"parent is done or archived. Finish the parent, or unlink the edge if it was never meant " +
			"to gate this run.",
		Actions: actions, FirstSeenAt: seenAt, LastSeenAt: now, Count: len(parentIDs),
		Data: map[string]any{"open_parents": openData},
	}}
}

func ruleStuckInBlocked(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	hours := cfgFloat(cfg, "blocked_stale_hours", 24)
	if task.Status != "blocked" {
		return nil
	}
	lastBlocked := latestEventTS(events, map[string]bool{"blocked": true})
	if lastBlocked == 0 {
		return nil
	}
	ageHours := float64(now-lastBlocked) / 3600.0
	if ageHours < hours {
		return nil
	}
	for _, e := range events {
		k := eventKind(e)
		if (k == "commented" || k == "unblocked") && eventTS(e) > lastBlocked {
			return nil
		}
	}
	return []Diagnostic{{
		Kind: "stuck_in_blocked", Severity: "warning",
		Title: fmt.Sprintf("Task has been blocked for %dh", int(ageHours)),
		Detail: fmt.Sprintf("This task transitioned to blocked %dh ago and has had no comments or "+
			"unblock attempts since. Blocked tasks are waiting for human input — check the block "+
			"reason and either unblock with feedback or answer with a comment.", int(ageHours)),
		Actions:     []DiagnosticAction{{Kind: "comment", Label: "Add a comment / unblock the task", Payload: map[string]any{}, Suggested: true}},
		FirstSeenAt: lastBlocked, LastSeenAt: lastBlocked, Count: 1,
		Data: map[string]any{"blocked_at": lastBlocked, "age_hours": math.Round(ageHours*10) / 10},
	}}
}

func ruleBlockUnblockCycling(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	threshold := positiveInt(cfg["block_cycle_threshold"], 3)
	window := cfgFloat(cfg, "block_cycle_window_seconds", 24*3600)
	cutoff := now - int64(window)
	cycles := 0
	seenUnblock := false
	var initialBlocked, lastCycle int64
	for _, e := range events {
		ts := eventTS(e)
		if ts < cutoff {
			continue
		}
		switch eventKind(e) {
		case "blocked":
			if initialBlocked == 0 {
				initialBlocked = ts
			}
			if seenUnblock {
				cycles++
				lastCycle = ts
				seenUnblock = false
			}
		case "unblocked":
			seenUnblock = true
		}
	}
	if cycles < threshold {
		return nil
	}
	var actions []DiagnosticAction
	if task.ID != "" {
		cmd := "hermes kanban events " + task.ID
		actions = append(actions, cliHint("Check block reasons: "+cmd, cmd, true))
	}
	first, last := now, now
	if initialBlocked != 0 {
		first = initialBlocked
	}
	if lastCycle != 0 {
		last = lastCycle
	}
	return []Diagnostic{{
		Kind: "block_unblock_cycling", Severity: "warning",
		Title: fmt.Sprintf("Task block→unblock cycled %dx in %dh", cycles, int(window/3600)),
		Detail: fmt.Sprintf("This task has been blocked %d times after being unblocked, suggesting the "+
			"unblock is not addressing the root cause and the worker keeps hitting the same wall. "+
			"Review the block reasons in the event history; a different intervention (reassign, "+
			"change scope, archive) may be needed.", cycles),
		Actions: actions, FirstSeenAt: first, LastSeenAt: last, Count: cycles,
		Data: map[string]any{"cycles": cycles, "window_seconds": int(window)},
	}}
}

func ruleStrandedInReady(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	threshold := cfgFloat(cfg, "stranded_threshold_seconds", 30*60)
	if task.Status != "ready" {
		return nil
	}
	if task.ClaimLock != nil && *task.ClaimLock != "" {
		return nil
	}
	assignee := ""
	if task.Assignee != nil {
		assignee = strings.TrimSpace(*task.Assignee)
	}
	if assignee == "" {
		return nil
	}
	lastReady := latestEventTS(events, map[string]bool{"created": true, "promoted": true, "reclaimed": true, "unblocked": true})
	if lastReady == 0 && task.CreatedAt != nil {
		lastReady = *task.CreatedAt
	}
	if lastReady == 0 {
		return nil
	}
	age := now - lastReady
	if float64(age) < threshold {
		return nil
	}
	ageStr := fmt.Sprintf("%dm", int(age/60))
	if age >= 3600 {
		ageStr = fmt.Sprintf("%.1fh", float64(age)/3600)
	}
	severity := "warning"
	if float64(age) >= threshold*6 {
		severity = "critical"
	} else if float64(age) >= threshold*2 {
		severity = "error"
	}
	actions := []DiagnosticAction{
		{Kind: "reassign", Label: "Reassign to a different worker", Payload: map[string]any{"current_assignee": assignee}},
		cliHint("Check dispatcher status", "hermes kanban diagnostics", false),
	}
	return []Diagnostic{{
		Kind: "stranded_in_ready", Severity: severity,
		Title: fmt.Sprintf("Ready for %s with no worker", ageStr),
		Detail: fmt.Sprintf("This task has been ready for %s but nothing has claimed it. Common causes: "+
			"assignee %q is misspelled, the profile was deleted, or the external worker "+
			"pool for this lane is down. Confirm the assignee is correct and that a worker is "+
			"actually polling for it.", ageStr, assignee),
		Actions: actions, FirstSeenAt: lastReady, LastSeenAt: lastReady, Count: 1,
		Data: map[string]any{"ready_since": lastReady, "age_seconds": int(age), "assignee": assignee, "threshold_seconds": int(threshold)},
	}}
}

func auxSlotExplicit(slot any) bool {
	m, ok := slot.(map[string]any)
	if !ok || m == nil {
		return false
	}
	provider := strings.ToLower(strings.TrimSpace(fmt.Sprint(m["provider"])))
	if provider != "" && provider != "auto" && provider != "<nil>" {
		return true
	}
	for _, key := range []string{"model", "base_url", "api_key"} {
		if strings.TrimSpace(fmt.Sprint(m[key])) != "" && fmt.Sprint(m[key]) != "<nil>" {
			return true
		}
	}
	return false
}

func mainModelVisible(raw map[string]any) bool {
	if raw == nil {
		return false
	}
	modelCfg, ok := raw["model"]
	if !ok || modelCfg == nil {
		return false
	}
	if m, ok := modelCfg.(map[string]any); ok {
		provider := strings.TrimSpace(fmt.Sprint(m["provider"]))
		model := strings.TrimSpace(fmt.Sprint(firstNonEmpty(m, "default", "model", "name")))
		return provider != "" && provider != "<nil>" && model != "" && model != "<nil>"
	}
	s := strings.TrimSpace(fmt.Sprint(modelCfg))
	return s != "" && s != "<nil>" && s != "map[]"
}

func firstNonEmpty(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" && fmt.Sprint(v) != "<nil>" {
			return v
		}
	}
	return ""
}

// TriageAuxStatus is official triage_aux_status.
func TriageAuxStatus(config DiagConfig) map[string]any {
	if config == nil {
		return nil
	}
	if explicit, ok := config["triage_aux_status"].(map[string]any); ok {
		return explicit
	}
	aux, _ := config["auxiliary"].(map[string]any)
	kanban, _ := config["kanban"].(map[string]any)
	_, hasModel := config["model"]
	if aux == nil && len(kanban) == 0 && !hasModel {
		return nil
	}
	if aux == nil {
		aux = map[string]any{}
	}
	auto := true
	if kanban != nil {
		if _, ok := kanban["auto_decompose"]; ok {
			auto = asBool(kanban["auto_decompose"], true)
		}
	}
	return map[string]any{
		"auto_decompose":      auto,
		"decomposer_explicit": auxSlotExplicit(aux["kanban_decomposer"]),
		"specifier_explicit":  auxSlotExplicit(aux["triage_specifier"]),
		"main_model_visible":  mainModelVisible(map[string]any{"model": config["model"]}),
	}
}

func asBool(v any, def bool) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "yes":
			return true
		case "false", "0", "no":
			return false
		}
	case int, int64:
		return asInt64(v) != nil && *asInt64(v) != 0
	}
	return def
}

func ruleTriageAuxUnavailable(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	if task.Status != "triage" {
		return nil
	}
	status := TriageAuxStatus(cfg)
	if status == nil {
		return nil
	}
	autoDecompose := asBool(status["auto_decompose"], true)
	mainVisible := asBool(status["main_model_visible"], false)
	decomposerExplicit := asBool(status["decomposer_explicit"], false)
	specifierExplicit := asBool(status["specifier_explicit"], false)
	var primarySlot, fallbackSlot, primaryDesc, detailPath string
	if autoDecompose {
		primarySlot, fallbackSlot, primaryDesc = "auxiliary.kanban_decomposer", "auxiliary.triage_specifier", "decomposer"
		detailPath = "Auto-decompose is on, so the dispatcher needs auxiliary.kanban_decomposer (with auxiliary.triage_specifier as a fallback for non-fan-out tasks)."
	} else {
		primarySlot, fallbackSlot, primaryDesc = "auxiliary.triage_specifier", "auxiliary.kanban_decomposer", "specifier"
		detailPath = "Auto-decompose is off, so triage tasks need `hermes kanban specify`, which uses auxiliary.triage_specifier."
	}
	primaryExplicit, fallbackExplicit := decomposerExplicit, specifierExplicit
	if !autoDecompose {
		primaryExplicit, fallbackExplicit = specifierExplicit, decomposerExplicit
	}
	if primaryExplicit || mainVisible {
		return nil
	}
	taskID := task.ID
	if taskID == "" {
		taskID = "<task_id>"
	}
	actions := []DiagnosticAction{
		cliHint("Configure "+primarySlot, "hermes config set "+primarySlot+".provider auto", true),
	}
	if !fallbackExplicit && !mainVisible {
		actions = append(actions, cliHint("Or configure fallback "+fallbackSlot, "hermes config set "+fallbackSlot+".provider auto", false))
	}
	if !autoDecompose {
		cmd := "hermes kanban specify " + taskID
		actions = append(actions, cliHint("Specify manually: "+cmd, cmd, false))
	}
	return []Diagnostic{{
		Kind: "triage_aux_unavailable", Severity: "warning",
		Title: fmt.Sprintf("Triage %s has no usable model", primaryDesc),
		Detail: "This task is still in triage and no working auxiliary model is visible to the " +
			"dispatcher. " + detailPath + " The default slot uses `provider: auto` which falls back to " +
			"the main model, but no main model is configured either. Configure the slot directly " +
			"or set a main model so the auto fallback can take over.",
		Actions: actions, FirstSeenAt: now, LastSeenAt: now, Count: 1,
		Data: map[string]any{"task_id": taskID, "auto_decompose": autoDecompose, "primary_slot": primarySlot, "main_model_visible": mainVisible},
	}}
}

func ruleStaleRunning(task DiagTask, events []ShowEvent, runs []ShowRun, now int64, cfg DiagConfig) []Diagnostic {
	grace := cfgFloat(cfg, "stale_running_grace_seconds", 60*60)
	if task.Status != "running" {
		return nil
	}
	if task.ClaimExpires == nil || float64(now-*task.ClaimExpires) < grace {
		return nil
	}
	lock := ""
	if task.ClaimLock != nil {
		lock = *task.ClaimLock
	}
	if !strings.HasPrefix(lock, HostPrefix()) {
		return nil
	}
	if task.LastHeartbeatAt != nil && (now-*task.LastHeartbeatAt) <= DefaultClaimHeartbeatMaxStaleSeconds {
		return nil
	}
	recorded := [][2]any{{task.WorkerPID, task.WorkerStartedAt}}
	var runID any
	if task.CurrentRunID != nil {
		runID = *task.CurrentRunID
	}
	for _, ev := range events {
		if runID != nil {
			if ev.RunID == nil || fmt.Sprint(ev.RunID) != fmt.Sprint(runID) {
				continue
			}
		}
		if eventKind(ev) == "spawned" || eventKind(ev) == "worker_bound" {
			payload := parsePayload(ev)
			recorded = append(recorded, [2]any{payload["pid"], payload["started_at"]})
		}
	}
	pidSet := map[int64]bool{}
	for _, pair := range recorded {
		if p := asInt64(pair[0]); p != nil {
			pidSet[*p] = true
		}
		if workerAlive(pair[0], pair[1]) {
			return nil
		}
	}
	var pids []int
	for p := range pidSet {
		pids = append(pids, int(p))
	}
	sort.Ints(pids)
	expires := *task.ClaimExpires
	expiredSeconds := now - expires
	ageStr := fmt.Sprintf("%dm", int(expiredSeconds/60))
	if expiredSeconds >= 3600 {
		ageStr = fmt.Sprintf("%.1fh", float64(expiredSeconds)/3600)
	}
	severity := "warning"
	if float64(expiredSeconds) >= grace*6 {
		severity = "critical"
	} else if float64(expiredSeconds) >= grace*2 {
		severity = "error"
	}
	pidLabel := "none"
	if len(pids) > 0 {
		parts := make([]string, len(pids))
		for i, p := range pids {
			parts[i] = strconv.Itoa(p)
		}
		pidLabel = strings.Join(parts, ", ")
	}
	var hb any
	if task.LastHeartbeatAt != nil {
		hb = *task.LastHeartbeatAt
	}
	return []Diagnostic{{
		Kind: "stale_running", Severity: severity,
		Title: fmt.Sprintf("Running %s past its expired claim with no live worker", ageStr),
		Detail: fmt.Sprintf("Nothing is executing this card and nothing has reclaimed it: the claim expired "+
			"%s ago, no heartbeat arrived inside the last hour, and no pid recorded for "+
			"the run (%s) is alive. The dispatcher "+
			"declines a reclaim when the run's owner receipt never resolved, so the card can "+
			"hold its profile's worker slot indefinitely while every card queued behind it "+
			"stays deferred. Check the card's log, then reclaim it.", ageStr, pidLabel),
		Actions: []DiagnosticAction{
			{Kind: "reclaim", Label: "Reclaim the dead claim", Payload: map[string]any{}, Suggested: true},
			cliHint("Reclaim from the CLI", "hermes kanban reclaim "+task.ID, false),
		},
		FirstSeenAt: expires, LastSeenAt: expires, Count: 1,
		Data: map[string]any{
			"claim_expires": expires, "expired_seconds": int(expiredSeconds),
			"recorded_pids": pids, "last_heartbeat_at": hb, "grace_seconds": int(grace),
		},
	}}
}
