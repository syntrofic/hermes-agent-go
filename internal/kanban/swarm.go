package kanban

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

const BlackboardPrefix = "[swarm:blackboard] "

// SwarmWorkerSpec is one --worker card.
type SwarmWorkerSpec struct {
	Profile            string
	Title              string
	Body               string
	Skills             []string
	Priority           int
	MaxRuntimeSeconds  *int
}

// SwarmCreated is official SwarmCreated.
type SwarmCreated struct {
	RootID         string   `json:"root_id"`
	WorkerIDs      []string `json:"worker_ids"`
	VerifierID     string   `json:"verifier_id"`
	SynthesizerID  string   `json:"synthesizer_id"`
}

// ParseWorkerArg is official parse_worker_arg: profile:title[:skill,skill].
func ParseWorkerArg(raw string) (SwarmWorkerSpec, error) {
	parts := strings.SplitN(raw, ":", 3)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return SwarmWorkerSpec{}, fmt.Errorf("worker must be profile:title or profile:title:skill,skill")
	}
	var skills []string
	if len(parts) == 3 && parts[2] != "" {
		for _, s := range strings.Split(parts[2], ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				skills = append(skills, s)
			}
		}
	}
	return SwarmWorkerSpec{Profile: parts[0], Title: parts[1], Body: parts[1], Skills: skills}, nil
}

func requireText(value, field string) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" {
		return "", fmt.Errorf("%s is required", field)
	}
	return text, nil
}

func swarmContext(rootID, goal string) string {
	return "\n\n## Swarm protocol\n- Swarm root / shared blackboard: `" + rootID + "`.\n- Read " +
		"sibling/parent handoffs from Kanban context before working.\n- Put machine-readable " +
		"facts in completion metadata.\n- Put cross-worker notes on the root task using " +
		"structured comments.\n- Goal: " + strings.TrimSpace(goal) + "\n"
}

// CreateSwarmOpts are create_swarm kwargs used by the CLI.
type CreateSwarmOpts struct {
	Goal                 string
	Workers              []SwarmWorkerSpec
	VerifierAssignee     string
	SynthesizerAssignee  string
	RootTitle            *string
	VerifierTitle        string
	SynthesizerTitle     string
	Tenant               *string
	CreatedBy            string
	Priority             int
	IdempotencyKey       *string
}

// CreateSwarm is official create_swarm (sequential txns; final state matches).
func CreateSwarm(db *sql.DB, opts CreateSwarmOpts) (SwarmCreated, error) {
	goal, err := requireText(opts.Goal, "goal")
	if err != nil {
		return SwarmCreated{}, err
	}
	verifierAssignee, err := requireText(opts.VerifierAssignee, "verifier_assignee")
	if err != nil {
		return SwarmCreated{}, err
	}
	synthesizerAssignee, err := requireText(opts.SynthesizerAssignee, "synthesizer_assignee")
	if err != nil {
		return SwarmCreated{}, err
	}
	if len(opts.Workers) == 0 {
		return SwarmCreated{}, fmt.Errorf("at least one worker is required")
	}
	for i, spec := range opts.Workers {
		if _, err := requireText(spec.Profile, fmt.Sprintf("workers[%d].profile", i+1)); err != nil {
			return SwarmCreated{}, err
		}
		if _, err := requireText(spec.Title, fmt.Sprintf("workers[%d].title", i+1)); err != nil {
			return SwarmCreated{}, err
		}
	}
	createdBy := opts.CreatedBy
	if strings.TrimSpace(createdBy) == "" {
		createdBy = "swarm-orchestrator"
	}
	verifierTitle := opts.VerifierTitle
	if verifierTitle == "" {
		verifierTitle = "Verify swarm outputs"
	}
	synthesizerTitle := opts.SynthesizerTitle
	if synthesizerTitle == "" {
		synthesizerTitle = "Synthesize swarm outputs"
	}

	rootTitle := fmt.Sprintf("Swarm: %s", swarmFirstLine(goal, 80))
	if opts.RootTitle != nil && strings.TrimSpace(*opts.RootTitle) != "" {
		rootTitle = strings.TrimSpace(*opts.RootTitle)
	}
	rootBody := "Kanban Swarm v1 planning/root card. This card is completed " +
		"immediately so parallel workers can start while it remains the " +
		"shared blackboard and audit anchor.\n\nGoal:\n" + goal

	cb := createdBy
	rootID, err := CreateTask(db, CreateOpts{
		Title: rootTitle, Body: &rootBody, Assignee: &cb, CreatedBy: &cb,
		Tenant: opts.Tenant, Priority: opts.Priority, IdempotencyKey: opts.IdempotencyKey,
		InitialStatus: "blocked",
	})
	if err != nil {
		return SwarmCreated{}, err
	}

	// Idempotent recovery from blackboard topology.
	if topo := latestBlackboard(db, rootID)["topology"]; topo != nil {
		if m, ok := topo.(map[string]any); ok {
			var workerIDs []string
			if raw, ok := m["worker_ids"].([]any); ok {
				for _, x := range raw {
					if s, ok := x.(string); ok && s != "" {
						workerIDs = append(workerIDs, s)
					}
				}
			}
			vid, _ := m["verifier_id"].(string)
			sid, _ := m["synthesizer_id"].(string)
			if len(workerIDs) > 0 && vid != "" && sid != "" {
				return SwarmCreated{RootID: rootID, WorkerIDs: workerIDs, VerifierID: vid, SynthesizerID: sid}, nil
			}
		}
	}

	ctxSuffix := swarmContext(rootID, goal)
	workerIDs := make([]string, 0, len(opts.Workers))
	for _, spec := range opts.Workers {
		body := (spec.Body) + ctxSuffix
		pri := spec.Priority
		if pri == 0 {
			pri = opts.Priority
		}
		assignee := spec.Profile
		wid, err := CreateTask(db, CreateOpts{
			Title: spec.Title, Body: &body, Assignee: &assignee, CreatedBy: &cb,
			Tenant: opts.Tenant, Priority: pri, Parents: []string{rootID},
			Skills: spec.Skills, MaxRuntimeSeconds: spec.MaxRuntimeSeconds,
		})
		if err != nil {
			return SwarmCreated{}, err
		}
		workerIDs = append(workerIDs, wid)
	}

	vBody := "Review every worker handoff and blackboard update. Gate the swarm: " +
		"complete only with metadata {\"gate\": \"pass\"} when evidence is " +
		"sufficient; otherwise block with exact missing work." + ctxSuffix
	verifierID, err := CreateTask(db, CreateOpts{
		Title: verifierTitle, Body: &vBody, Assignee: &verifierAssignee, CreatedBy: &cb,
		Tenant: opts.Tenant, Priority: opts.Priority, Parents: workerIDs,
		Skills: []string{"requesting-code-review"},
	})
	if err != nil {
		return SwarmCreated{}, err
	}

	sBody := "Synthesize the verified worker outputs into the final deliverable. " +
		"Do not start until the verifier has passed the gate." + ctxSuffix
	synthesizerID, err := CreateTask(db, CreateOpts{
		Title: synthesizerTitle, Body: &sBody, Assignee: &synthesizerAssignee, CreatedBy: &cb,
		Tenant: opts.Tenant, Priority: opts.Priority, Parents: []string{verifierID},
		Skills: []string{"humanizer"},
	})
	if err != nil {
		return SwarmCreated{}, err
	}

	created := SwarmCreated{RootID: rootID, WorkerIDs: workerIDs, VerifierID: verifierID, SynthesizerID: synthesizerID}
	topoVal := map[string]any{
		"root_id": created.RootID, "worker_ids": created.WorkerIDs,
		"verifier_id": created.VerifierID, "synthesizer_id": created.SynthesizerID,
		"goal": goal,
	}
	if err := postBlackboardUpdate(db, rootID, createdBy, "topology", topoVal); err != nil {
		return SwarmCreated{}, err
	}

	activationSummary := "Swarm topology planned; root remains the shared blackboard."
	activated, err := activateSwarmRoot(db, rootID, activationSummary, map[string]any{
		"kind": "kanban_swarm_v1", "goal": goal, "worker_count": len(workerIDs),
	})
	if err != nil {
		return SwarmCreated{}, err
	}
	if activated {
		if _, err := RecomputeReady(db, 2); err != nil {
			return SwarmCreated{}, err
		}
	}
	return created, nil
}

func swarmFirstLine(s string, max int) string {
	line := strings.Split(s, "\n")[0]
	if len(line) > max {
		return line[:max]
	}
	return line
}

func postBlackboardUpdate(db *sql.DB, rootID, author, key string, value any) error {
	if _, err := requireText(rootID, "root_id"); err != nil {
		return err
	}
	if _, err := requireText(author, "author"); err != nil {
		return err
	}
	if _, err := requireText(key, "key"); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"key": key, "value": value})
	if err != nil {
		return err
	}
	_, err = AddComment(db, rootID, author, BlackboardPrefix+string(payload))
	return err
}

func latestBlackboard(db *sql.DB, rootID string) map[string]any {
	rows, err := db.Query(`SELECT author, body FROM task_comments WHERE task_id = ? ORDER BY created_at ASC, id ASC`, rootID)
	if err != nil {
		return map[string]any{}
	}
	defer rows.Close()
	merged := map[string]any{}
	authors := map[string]string{}
	for rows.Next() {
		var author, body string
		if err := rows.Scan(&author, &body); err != nil {
			continue
		}
		if !strings.HasPrefix(body, BlackboardPrefix) {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(body[len(BlackboardPrefix):]), &payload); err != nil {
			continue
		}
		key, _ := payload["key"].(string)
		if key == "" {
			continue
		}
		merged[key] = payload["value"]
		authors[key] = author
	}
	if len(authors) > 0 {
		merged["_authors"] = authors
	}
	return merged
}

func activateSwarmRoot(db *sql.DB, rootID, summary string, metadata map[string]any) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`
		UPDATE tasks
		   SET status = 'done', completed_at = ?, claim_lock = NULL, claim_expires = NULL, worker_pid = NULL
		 WHERE id = ? AND status = 'blocked'`, nowUnix(), rootID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return false, nil
	}
	sum := summary
	runID, err := synthesizeEndedRun(tx, rootID, "completed", &sum, nil, metadata, nil)
	if err != nil {
		return false, err
	}
	var sumPayload any
	if summary != "" {
		s := summary
		if len(s) > 400 {
			s = s[:400]
		}
		sumPayload = s
	}
	if err := AppendEvent(tx, rootID, "completed", map[string]any{
		"result_len": 0, "summary": sumPayload,
	}, &runID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
